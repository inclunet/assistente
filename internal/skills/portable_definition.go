package skills

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"assistente/internal/pluginpackage"
)

const portableSkillEntryLimit = 4096

// PortableDefinitions indexes the exact directory entries discovered for one
// operation. Each reader returns regular files keyed by skill-relative path.
type PortableDefinitions map[string]func() (map[string][]byte, error)

func (m *Manager) DiscoverPortableDefinitions() (PortableDefinitions, error) {
	items, err := m.discoverNative()
	definitions := make(PortableDefinitions, len(items))
	for _, item := range items {
		definitions[item.slug] = func() (map[string][]byte, error) { return readPortableDefinition(item) }
	}
	return definitions, err
}

// ReadBuilderSkillFiles captures the selected native instruction files and their
// supporting files with the same source precedence as the native catalog.
func (m *Manager) ReadBuilderSkillFiles(selected []string, budget int) (map[string][]byte, error) {
	items, _ := m.discoverNative()
	bySlug := make(map[string]discoveredSkill, len(items))
	for _, item := range items {
		bySlug[item.slug] = item
	}
	files := map[string][]byte{}
	remainingEntries := portableSkillEntryLimit
	for _, key := range selected {
		if _, exists := files[path.Join(key, skillFile)]; exists {
			return nil, errors.New("PLUGIN_BUILDER_KEY")
		}
		item, ok := bySlug[key]
		if !ok {
			return nil, fmt.Errorf("PLUGIN_BUILDER_SKILL_UNAVAILABLE:%s", key)
		}
		err := collectPortableSkill(item, key, &remainingEntries, &budget, files)
		if errors.Is(err, pluginpackage.ErrTooLarge) {
			return nil, errors.New("PLUGIN_BUILDER_SIZE")
		}
		if err != nil {
			return nil, fmt.Errorf("PLUGIN_BUILDER_SKILL_UNAVAILABLE:%s", key)
		}
	}
	return files, nil
}

func collectSkillFiles(root *os.Root, prefix, dir string, depth int, entriesLeft, budget *int, files map[string][]byte) error {
	if depth > 16 {
		return pluginpackage.ErrTooLarge
	}
	folder, err := root.Open(filepath.FromSlash(dir))
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	for {
		entries, readErr := folder.ReadDir(64)
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		for _, entry := range entries {
			*entriesLeft--
			if *entriesLeft < 0 {
				return pluginpackage.ErrTooLarge
			}
			if strings.EqualFold(entry.Name(), ".git") {
				continue
			}
			name := path.Join(dir, entry.Name())
			if entry.Type()&os.ModeSymlink != 0 {
				return os.ErrInvalid
			}
			if entry.IsDir() {
				if err := collectSkillFiles(root, prefix, name, depth+1, entriesLeft, budget, files); err != nil {
					return err
				}
				continue
			}
			if !entry.Type().IsRegular() {
				return os.ErrInvalid
			}
			data, err := pluginpackage.ReadFile(root, name, int64(min(*budget, 1<<20)))
			if err != nil {
				return err
			}
			if strings.EqualFold(path.Ext(name), ".md") && !utf8.Valid(data) {
				return os.ErrInvalid
			}
			*budget -= len(data)
			files[path.Join(prefix, name)] = data
		}
		if readErr == io.EOF {
			return nil
		}
	}
}

func openPortableSkillRoot(item discoveredSkill) (*os.Root, error) {
	base, err := os.OpenRoot(filepath.Dir(filepath.Dir(item.path)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = base.Close() }()
	return base.OpenRoot(item.slug)
}

func readPortableDefinition(item discoveredSkill) (map[string][]byte, error) {
	files := map[string][]byte{}
	entries, budget := portableSkillEntryLimit, pluginpackage.MaxPackageBytes
	if err := collectPortableSkill(item, "", &entries, &budget, files); err != nil {
		return nil, err
	}
	return files, nil
}

func collectPortableSkill(item discoveredSkill, prefix string, entries, budget *int, files map[string][]byte) error {
	root, err := openPortableSkillRoot(item)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := collectSkillFiles(root, prefix, ".", 0, entries, budget, files); err != nil {
		return err
	}
	if _, ok := files[path.Join(prefix, skillFile)]; !ok {
		return os.ErrNotExist
	}
	return nil
}

// WithLinkableDefinitions keeps application-managed edits coordinated with the
// acceptance of a plugin link. Display-name aliases cannot supply a slug.
func (m *Manager) WithLinkableDefinitions(use func(PortableDefinitions, error) error) error {
	m.definitionsMu.RLock()
	defer m.definitionsMu.RUnlock()
	items, discoveryErr := m.discoverNative()
	definitions := make(PortableDefinitions, len(items))
	aliases := map[string]bool{}
	for _, item := range items {
		definitions[item.slug] = func() (map[string][]byte, error) { return readPortableDefinition(item) }
		alias, err := nativeSelectionName(item)
		if err != nil {
			discoveryErr = err
			continue
		}
		if alias != "" && alias != item.slug {
			aliases[alias] = true
		}
	}
	for name := range aliases {
		definitions[name] = func() (map[string][]byte, error) { return nil, errors.New("skill name is a display alias") }
	}
	return use(definitions, discoveryErr)
}

func nativeSelectionName(item discoveredSkill) (string, error) {
	root, err := os.OpenRoot(filepath.Dir(item.path))
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	f, err := pluginpackage.OpenRegularFile(root, skillFile)
	if errors.Is(err, os.ErrInvalid) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	// Parse accepts leading whitespace and a closing delimiter at the start of a line.
	r := bufio.NewReader(f)
	for {
		ch, err := r.ReadByte()
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if ch != ' ' && ch != '\t' && ch != '\r' && ch != '\n' {
			if err := r.UnreadByte(); err != nil {
				return "", err
			}
			break
		}
	}
	opening, err := r.Peek(len(frontmatterDelimiter))
	if err != nil && err != io.EOF {
		return "", err
	}
	if string(opening) != frontmatterDelimiter {
		return "", nil
	}
	var header bytes.Buffer
	for {
		chunk, err := r.ReadSlice('\n')
		header.Write(chunk)
		if header.Len() > 1<<20 {
			return "", errors.New("skill frontmatter exceeds review limit")
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		next, err := r.Peek(len(frontmatterDelimiter))
		if err != nil && err != io.EOF {
			return "", err
		}
		if string(next) == frontmatterDelimiter {
			header.WriteString(frontmatterDelimiter)
			break
		}
	}
	meta, _, err := Parse(header.String())
	if err != nil {
		return "", nil
	} // The native catalog also skips invalid definitions.
	return meta.Name, nil
}
