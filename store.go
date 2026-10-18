package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ErrBusy means another mutation owns the installation lock. Locks are never
// removed automatically: an interrupted install needs an operator to inspect it.
var ErrBusy = errors.New("plugin manager is busy")

// Manager stores immutable bundles and an atomically replaced installation index.
// It never starts a bundle's commands, hooks or MCP servers.
type Manager struct {
	root string
	mu   sync.Mutex
}

type installationIndex struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

func NewManager(root string) (*Manager, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("plugin root is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin root: %w", err)
	}
	if err := ensureDirectory(abs); err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin root: %w", err)
	}
	if err := ensureDirectory(filepath.Join(resolved, "bundles")); err != nil {
		return nil, err
	}
	return &Manager{root: resolved}, nil
}

func (m *Manager) Root() string { return m.root }

func ensureDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create plugin directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("plugin directory must not be a symlink or special file: %s", path)
	}
	return nil
}

func (m *Manager) lock() (func(), error) {
	m.mu.Lock()
	lock := filepath.Join(m.root, ".mutation.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		m.mu.Unlock()
		if os.IsExist(err) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("lock plugin manager: %w", err)
	}
	return func() {
		_ = os.Remove(lock)
		m.mu.Unlock()
	}, nil
}

func (m *Manager) readIndex() (installationIndex, error) {
	index := installationIndex{Version: 1, Entries: []Entry{}}
	path := filepath.Join(m.root, "index.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return index, nil
	}
	if err != nil {
		return index, fmt.Errorf("read plugin index: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return index, fmt.Errorf("plugin index must be a regular file smaller than 8 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return index, fmt.Errorf("read plugin index: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, (8<<20)+1))
	if err := decoder.Decode(&index); err != nil {
		return index, fmt.Errorf("parse plugin index: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return index, fmt.Errorf("plugin index contains trailing data")
	}
	if index.Version != 1 {
		return index, fmt.Errorf("unsupported plugin index version %d", index.Version)
	}
	seen := make(map[string]bool, len(index.Entries))
	for _, entry := range index.Entries {
		if seen[entry.Name] {
			return index, fmt.Errorf("duplicate plugin index entry %q", entry.Name)
		}
		seen[entry.Name] = true
	}
	return index, nil
}

func (m *Manager) writeIndex(index installationIndex) error {
	index.Version = 1
	sort.Slice(index.Entries, func(i, j int) bool { return index.Entries[i].Name < index.Entries[j].Name })
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal plugin index: %w", err)
	}
	if len(data)+1 > 8<<20 {
		return fmt.Errorf("plugin index exceeds 8 MiB")
	}
	file, err := os.CreateTemp(m.root, ".index-*.json")
	if err != nil {
		return fmt.Errorf("stage plugin index: %w", err)
	}
	path := file.Name()
	defer os.Remove(path)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		file.Close()
		return fmt.Errorf("write plugin index: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return fmt.Errorf("sync plugin index: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close plugin index: %w", err)
	}
	if err := os.Rename(path, filepath.Join(m.root, "index.json")); err != nil {
		return fmt.Errorf("replace plugin index: %w", err)
	}
	return nil
}

// List verifies every immutable snapshot. A corrupt bundle is returned with an
// Error while valid siblings remain available. An unreadable index is global.
func (m *Manager) List() ([]Installed, error) {
	index, err := m.readIndex()
	if err != nil {
		return nil, err
	}
	out := make([]Installed, 0, len(index.Entries))
	for _, entry := range index.Entries {
		installed, err := m.inspect(entry)
		if err != nil {
			installed = Installed{Entry: entry, Error: err.Error()}
		}
		out = append(out, installed)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Entry.Name < out[j].Entry.Name })
	return out, nil
}

func (m *Manager) Get(name string) (Installed, error) {
	if err := validateName(name); err != nil {
		return Installed{}, err
	}
	index, err := m.readIndex()
	if err != nil {
		return Installed{}, err
	}
	for _, entry := range index.Entries {
		if entry.Name == name {
			return m.inspect(entry)
		}
	}
	return Installed{}, fmt.Errorf("plugin %q is not installed", name)
}

func (m *Manager) inspect(entry Entry) (Installed, error) {
	out := Installed{Entry: entry}
	path, err := m.bundlePath(entry)
	if err != nil {
		return out, err
	}
	digest, err := hashDirectory(path)
	if err != nil {
		return out, fmt.Errorf("verify plugin %q: %w", entry.Name, err)
	}
	if digest != entry.Digest {
		return out, fmt.Errorf("plugin %q contents do not match the installed digest", entry.Name)
	}
	bundle, err := Read(path)
	if err != nil {
		return out, fmt.Errorf("read plugin %q: %w", entry.Name, err)
	}
	if bundle.Manifest.Name != entry.Name || bundle.Manifest.Version != entry.Version {
		return out, fmt.Errorf("plugin %q manifest does not match the installation index", entry.Name)
	}
	if entry.Enabled && executableBundle(bundle) && !entry.Trusted {
		return out, fmt.Errorf("plugin %q has executable components without explicit trust", entry.Name)
	}
	out.Bundle = bundle
	return out, nil
}

func (m *Manager) bundlePath(entry Entry) (string, error) {
	if err := validateName(entry.Name); err != nil {
		return "", err
	}
	if len(entry.Digest) != 64 || strings.Trim(entry.Digest, "0123456789abcdef") != "" {
		return "", fmt.Errorf("plugin %q has an invalid digest", entry.Name)
	}
	path := filepath.Join(m.root, "bundles", entry.Name, entry.Digest)
	for _, dir := range []string{m.root, filepath.Join(m.root, "bundles"), filepath.Dir(path), path} {
		info, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("plugin snapshot path is not a regular directory")
		}
	}
	return path, nil
}

func executableBundle(bundle *Bundle) bool {
	return len(bundle.MCPServers) != 0 || len(bundle.Hooks.PreToolUse) != 0 || len(bundle.Hooks.PostToolUse) != 0
}

func (m *Manager) Enable(name string, enabled bool) error {
	if err := validateName(name); err != nil {
		return err
	}
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	index, err := m.readIndex()
	if err != nil {
		return err
	}
	for i := range index.Entries {
		entry := &index.Entries[i]
		if entry.Name != name {
			continue
		}
		if enabled {
			installed, err := m.inspect(*entry)
			if err != nil {
				return err
			}
			if executableBundle(installed.Bundle) && !entry.Trusted {
				return fmt.Errorf("plugin %q requires an explicit trusted installation before enabling MCP servers or hooks", name)
			}
		}
		entry.Enabled = enabled
		return m.writeIndex(index)
	}
	return fmt.Errorf("plugin %q is not installed", name)
}

func (m *Manager) Remove(name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	index, err := m.readIndex()
	if err != nil {
		return err
	}
	for i, entry := range index.Entries {
		if entry.Name != name {
			continue
		}
		index.Entries = append(index.Entries[:i], index.Entries[i+1:]...)
		// A running host can still hold absolute paths into this immutable
		// snapshot. Unregister the plugin without breaking that runtime's files.
		return m.writeIndex(index)
	}
	return fmt.Errorf("plugin %q is not installed", name)
}
