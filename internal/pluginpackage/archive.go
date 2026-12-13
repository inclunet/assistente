package pluginpackage

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Archive indexes regular files without extracting or executing a package.
// Git hosting providers typically wrap the repository under a single directory.
type Archive struct {
	files map[string]*zip.File
}

// Bound the central directory before archive/zip allocates one File per entry.
// The supported size and entry limits fit the single-disk classic ZIP format.
func validateDirectory(data []byte) error {
	return uniqueDirectory(func(yield func(bool) bool) {
		const endSize = 22
		first := true
		for end := len(data) - endSize; end >= max(0, len(data)-endSize-65535); end-- {
			record := data[end:]
			if string(record[:4]) != "PK\x05\x06" || int(binary.LittleEndian.Uint16(record[20:])) != len(record)-endSize {
				continue
			}
			// archive/zip can select a later signature with a shorter comment.
			if first && len(record) >= endSize+4 && bytes.Contains(record[4:len(record)-endSize+4], []byte("PK\x05\x06")) {
				yield(false)
				return
			}
			first = false
			if !yield(validDirectoryAt(data, end, record)) {
				return
			}
		}
	})
}

// The last record must be valid. Scan earlier candidates to establish uniqueness.
func uniqueDirectory(candidates iter.Seq[bool]) error {
	found := false
	for valid := range candidates {
		if !found && !valid || found && valid {
			return fs.ErrInvalid
		}
		found = true
	}
	if !found {
		return fs.ErrInvalid
	}
	return nil
}

func validDirectoryAt(data []byte, end int, record []byte) bool {
	count := int(binary.LittleEndian.Uint16(record[10:]))
	if count > 16384 || binary.LittleEndian.Uint32(record[4:]) != 0 || int(binary.LittleEndian.Uint16(record[8:])) != count {
		return false
	}
	offset := int64(binary.LittleEndian.Uint32(record[16:]))
	size := int64(binary.LittleEndian.Uint32(record[12:]))
	if offset+size != int64(end) {
		return false
	}
	dir := data[offset:end]
	for n := 0; n < count; n++ {
		if len(dir) < 46 || string(dir[:4]) != "PK\x01\x02" {
			return false
		}
		length := 46
		for _, start := range []int{28, 30, 32} {
			length += int(binary.LittleEndian.Uint16(dir[start:]))
		}
		if length > len(dir) {
			return false
		}
		dir = dir[length:]
	}
	return len(dir) == 0
}

func OpenArchive(data []byte) (*Archive, error) {
	if err := validateDirectory(data); err != nil {
		return nil, err
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(reader.File) > 16384 {
		return nil, errors.New("PLUGIN_ARCHIVE_LIMIT")
	}
	names := make(map[string]bool)
	directories := make(map[string]string)
	files := make(map[string]*zip.File)
	var total uint64
	for _, file := range reader.File {
		name := strings.TrimSuffix(file.Name, "/")
		key := strings.ToLower(name)
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || strings.Count(name, "/") > maxDepth+2 || names[key] {
			return nil, fs.ErrInvalid
		}
		names[key] = true
		if previous, ok := directories[key]; ok && (!file.FileInfo().IsDir() || previous != name) {
			return nil, fs.ErrInvalid
		}
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			lower := strings.ToLower(dir)
			if previous, ok := directories[lower]; ok && previous != dir {
				return nil, fs.ErrInvalid
			}
			if names[lower] && directories[lower] == "" {
				return nil, fs.ErrInvalid
			}
			directories[lower] = dir
		}
		if file.FileInfo().IsDir() {
			directories[key] = name
			continue
		}
		if !file.Mode().IsRegular() || file.UncompressedSize64 > 32<<20 {
			return nil, fs.ErrInvalid
		}
		total += file.UncompressedSize64
		if total > 128<<20 {
			return nil, errors.New("PLUGIN_ARCHIVE_LIMIT")
		}
		files[name] = file
	}
	if len(files) == 0 {
		return nil, fs.ErrInvalid
	}
	return &Archive{files: files}, nil
}

func (a *Archive) Read(name string, limit int64) ([]byte, error) {
	file := a.files[name]
	if file == nil {
		return nil, fs.ErrNotExist
	}
	if file.UncompressedSize64 > uint64(limit) {
		return nil, errors.New("PLUGIN_ARCHIVE_LIMIT")
	}
	r, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("PLUGIN_ARCHIVE_LIMIT")
	}
	return data, nil
}

func (a *Archive) Has(name string) bool {
	return a.files[name] != nil
}

func (a *Archive) Wrapper() string {
	var prefix string
	for name := range a.files {
		dir, _, ok := strings.Cut(name, "/")
		if !ok {
			return ""
		}
		if prefix != "" && prefix != dir+"/" {
			return ""
		}
		prefix = dir + "/"
	}
	return prefix
}

// InspectLocalZIP reads a selected archive again for each review or installation.
func InspectLocalZIP(filename string) (*LocalSnapshot, error) {
	return InspectCheckedZIP(filename, nil)
}

func InspectCheckedZIP(filename string, check ReadCheck) (*LocalSnapshot, error) {
	absolute, err := filepath.Abs(filename)
	if err != nil {
		return nil, err
	}
	archive, _, err := OpenCheckedArchive(absolute, check)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{".", strings.TrimSuffix(archive.Wrapper(), "/")} {
		if dir == "" || strings.EqualFold(dir, ".git") {
			continue
		}
		for _, candidate := range manifestFiles {
			if archive.Has(path.Join(dir, candidate.name)) {
				return archive.Package(absolute, dir)
			}
		}
	}
	return nil, ErrMissingManifest
}

// OpenLocalArchive hashes the same bounded bytes that are indexed.
func OpenLocalArchive(filename string) (*Archive, string, error) {
	return OpenCheckedArchive(filename, nil)
}

// OpenCheckedArchive admits the opened ZIP before reading and decoding it.
func OpenCheckedArchive(filename string, check ReadCheck) (*Archive, string, error) {
	if !filepath.IsAbs(filename) {
		return nil, "", fs.ErrInvalid
	}
	parent, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = parent.Close() }()
	data, err := ReadCheckedFile(parent, filepath.Base(filename), MaxPackageBytes, check)
	if err != nil {
		return nil, "", err
	}
	archive, err := OpenArchive(data)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	return archive, hex.EncodeToString(sum[:]), nil
}

func (a *Archive) Package(origin, dir string) (*LocalSnapshot, error) {
	for _, part := range strings.Split(dir, "/") {
		if strings.EqualFold(part, ".git") {
			return nil, fs.ErrInvalid
		}
	}
	snap := &LocalSnapshot{Origin: origin, Files: make(map[string][]byte)}
	prefix := strings.TrimSuffix(dir, "/") + "/"
	if dir == "." {
		prefix = ""
	}
	var total int64
files:
	for name := range a.files {
		rel, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		for _, part := range strings.Split(rel, "/") {
			if strings.EqualFold(part, ".git") {
				continue files
			}
		}
		if len(snap.Files) >= maxEntries || strings.Count(rel, "/") > maxDepth {
			return nil, fs.ErrInvalid
		}
		data, err := a.Read(path.Join(dir, rel), min(MaxFileBytes, MaxPackageBytes-total))
		if err != nil {
			return nil, fmt.Errorf("package archive: %w", err)
		}
		total += int64(len(data))
		snap.Files[rel] = data
	}
	return finishSnapshot(snap, "")
}
