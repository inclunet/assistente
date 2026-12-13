package pluginpackage

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"sort"
	"strings"
)

// LocalSnapshot contains exactly the bytes inspected for this revision.
type LocalSnapshot struct {
	DiscoveryAuthentication     string
	DiscoveryRepositoryRevision string
	DiscoveryRepositoryID       string
	Origin                      string
	Manifest                    Manifest
	Warnings                    []string
	Digest                      string
	Files                       map[string][]byte
}

const (
	maxEntries = 2048
	maxDepth   = 32
	// MaxFileBytes bounds the uncompressed size of one packaged file.
	MaxFileBytes = 8 << 20
	// MaxPackageBytes bounds both the input ZIP and its uncompressed file data.
	MaxPackageBytes = 32 << 20
)

// FitsSnapshotLimits reports whether the total file count and uncompressed bytes fit a package.
func FitsSnapshotLimits(fileCount int, totalBytes int64) bool {
	return fileCount <= maxEntries && totalBytes <= MaxPackageBytes
}

// InspectLocal captures package data without running it. Relative file names
// and lengths are part of the content hash, so moves change the revision.
func InspectLocal(dir string) (*LocalSnapshot, error) {
	return InspectCheckedDirectory(dir, nil)
}

// InspectCheckedDirectory admits each opened member and directory during inspection.
func InspectCheckedDirectory(dir string, check ReadCheck) (*LocalSnapshot, error) {
	return inspectLocal(dir, maxEntries, maxDepth, MaxFileBytes, MaxPackageBytes, check)
}

func inspectLocal(dir string, entryLimit, depthLimit int, fileLimit, byteLimit int64, check ReadCheck) (*LocalSnapshot, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return inspectOpened(root, absolute, entryLimit, depthLimit, fileLimit, byteLimit, check)
}

// InspectRepositoryPackage anchors both the package root and its members in
// the selected marketplace. Reopening an unchecked joined path would allow a
// concurrent directory replacement between preview and installation.
func InspectRepositoryPackage(directory, expectedRoot, relative string, check ReadCheck) (*LocalSnapshot, error) {
	if !fs.ValidPath(relative) || relative == "." {
		return nil, fs.ErrInvalid
	}
	local, err := filepath.Localize(relative)
	if err != nil {
		return nil, err
	}
	repo, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = repo.Close() }()
	identity, err := RootIdentity(repo)
	if err != nil {
		return nil, err
	}
	if identity != expectedRoot {
		return nil, fs.ErrInvalid
	}
	root, err := repo.OpenRoot(local)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return inspectOpened(root, filepath.Join(directory, local), maxEntries, maxDepth, MaxFileBytes, MaxPackageBytes, check)
}

func inspectOpened(root *os.Root, absolute string, entryLimit, depthLimit int, fileLimit, byteLimit int64, check ReadCheck) (*LocalSnapshot, error) {
	snapshot := &LocalSnapshot{Files: make(map[string][]byte)}
	manifestPath, manifest, _, _, err := LocateManifest(func(name string) ([]byte, error) {
		return ReadCheckedFile(root, name, min(int64(1<<20), byteLimit, fileLimit), check)
	})
	if err != nil {
		return nil, err
	}
	snapshot.Files[manifestPath] = manifest
	if err := collectFiles(root, snapshot, absolute, manifestPath, entryLimit, depthLimit, fileLimit, byteLimit-int64(len(manifest)), check); err != nil {
		return nil, err
	}
	return finishSnapshot(snapshot, manifestPath)
}

// DistributionFiles reads a user-selected distribution using the same limits
// and root confinement as an installed package. No plugin manifest is required.
func DistributionFiles(root *os.Root, budget int64) (map[string][]byte, error) {
	snapshot := &LocalSnapshot{Files: make(map[string][]byte)}
	err := collectFiles(root, snapshot, root.Name(), "", maxEntries, maxDepth, MaxFileBytes, min(budget, int64(MaxPackageBytes)), nil)
	return snapshot.Files, err
}

func collectFiles(root *os.Root, snapshot *LocalSnapshot, absolute, manifestPath string, entryLimit, depthLimit int, fileLimit, byteLimit int64, check ReadCheck) error {
	remaining := byteLimit
	entriesLeft := entryLimit
	foundManifest := false
	var collect func(string, int) error
	collect = func(dir string, depth int) error {
		if depth > depthLimit {
			return fmt.Errorf("package directories exceed depth limit")
		}
		opened, err := root.OpenFile(filepath.FromSlash(dir), os.O_RDONLY|readFlags, 0)
		if err != nil {
			return err
		}
		defer func() { _ = opened.Close() }()
		if check != nil {
			info, err := opened.Stat()
			if err != nil {
				return err
			}
			if err := check(filepath.Join(absolute, filepath.FromSlash(dir)), info); err != nil {
				return err
			}
		}
		if depth == 0 {
			snapshot.Origin, err = packageOrigin(opened, absolute)
			if err != nil {
				return err
			}
			current, err := opened.Stat()
			if err != nil {
				return err
			}
			location, err := os.Stat(snapshot.Origin)
			if err != nil {
				return err
			}
			if !os.SameFile(current, location) {
				return fmt.Errorf("package directory changed during inspection")
			}
		}
		for {
			entries, err := opened.ReadDir(64)
			if err != nil && err != io.EOF {
				return err
			}
			for _, entry := range entries {
				entriesLeft--
				if entriesLeft < 0 {
					return fmt.Errorf("package exceeds entry limit")
				}
				name := path.Join(dir, entry.Name())
				if strings.EqualFold(name, manifestPath) {
					if foundManifest {
						return fmt.Errorf("ambiguous %s entries", manifestPath)
					}
					foundManifest = true
					continue
				}
				if strings.EqualFold(entry.Name(), ".git") {
					continue
				}
				if !fs.ValidPath(name) {
					return fs.ErrInvalid
				}
				if entry.IsDir() {
					if err := collect(name, depth+1); err != nil {
						return err
					}
					continue
				}
				data, err := ReadCheckedFile(root, name, min(remaining, fileLimit), check)
				if err != nil {
					return fmt.Errorf("read package file %q: %w", name, err)
				}
				snapshot.Files[name] = data
				remaining -= int64(len(data))
			}
			if err == io.EOF {
				break
			}
		}
		return nil
	}
	if err := collect(".", 0); err != nil {
		return err
	}
	if manifestPath != "" && !foundManifest {
		return fmt.Errorf("%s disappeared during inspection: %w", manifestPath, fs.ErrNotExist)
	}
	return nil
}

func finishSnapshot(snapshot *LocalSnapshot, manifestPath string) (*LocalSnapshot, error) {
	captured, metadata, warnings, err := CapturedManifest(snapshot.Files)
	if err != nil {
		return nil, err
	}
	if manifestPath != "" && captured != manifestPath {
		return nil, fmt.Errorf("package manifest changed during inspection")
	}
	for manifestName := range snapshot.Files {
		if !strings.EqualFold(manifestName, "gemini-extension.json") {
			continue
		}
		// Installed extensions store user-supplied settings in this root file.
		for name := range snapshot.Files {
			if strings.EqualFold(name, ".env") {
				delete(snapshot.Files, name)
			}
		}
		break
	}
	snapshot.Manifest, snapshot.Warnings = metadata, warnings
	snapshot.Digest = FilesDigest(snapshot.Files)
	return snapshot, nil
}

// FilesDigest fingerprints file names and full contents in a deterministic order.
func FilesDigest(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		data := files[name]
		_, _ = h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(name))))
		_, _ = io.WriteString(h, name)
		_, _ = h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(data))))
		_, _ = h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func RootIdentity(root *os.Root) (string, error) {
	file, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	return directoryID(file)
}
