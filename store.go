package plugins

import (
	"crypto/rand"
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

// ErrBusy marks an active writer or an unrecognized lock needing inspection.
var ErrBusy = errors.New("plugin manager is busy")

// Manager stores immutable bundles and an atomically replaced installation index.
// It never starts a bundle's commands, hooks or MCP servers.
type Manager struct {
	root            string
	mu              sync.Mutex
	hostCatalog     bool
	privateIdentity *[3]os.FileInfo
	missing         bool
	apiMap          *Manager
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

const guardMarker = "guard-v1"

func (m *Manager) lock() (func(), error) {
	m.mu.Lock()
	if err := m.verifyPrivateCatalog(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	lock := filepath.Join(m.root, ".mutation.lock")
	guard, err := acquireGuard(filepath.Join(m.root, ".mutation.guard"))
	if err != nil {
		m.mu.Unlock()
		if errors.Is(err, ErrBusy) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("acquire plugin guard: %w", err)
	}
	release := func() {
		if guard != nil {
			_ = guard.Close()
		}
		m.mu.Unlock()
	}
	if guard != nil {
		info, statErr := guard.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			release()
			return nil, fmt.Errorf("invalid plugin guard")
		}
	}
	marker := filepath.Join(lock, guardMarker)
	if err := os.Mkdir(lock, 0700); err != nil {
		if !os.IsExist(err) {
			release()
			return nil, fmt.Errorf("lock plugin manager: %w", err)
		}
		// A legacy owner creates an empty directory and holds no file handle.
		// Only the exact marked layout can be reused while holding our OS guard.
		if guard == nil || !interruptedMutation(lock) {
			release()
			return nil, ErrBusy
		}
	} else if guard != nil {
		if err := os.Mkdir(marker, 0700); err != nil {
			_ = os.Remove(lock)
			release()
			return nil, fmt.Errorf("mark plugin lock: %w", err)
		}
	}
	return func() {
		if guard != nil {
			_ = os.Remove(marker)
		}
		_ = os.Remove(lock)
		release()
	}, nil
}

func interruptedMutation(lock string) bool {
	info, err := os.Lstat(lock)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	entries, err := os.ReadDir(lock)
	if err != nil || len(entries) != 1 || entries[0].Name() != guardMarker || !entries[0].IsDir() || entries[0].Type()&os.ModeSymlink != 0 {
		return false
	}
	children, err := os.ReadDir(filepath.Join(lock, guardMarker))
	return err == nil && len(children) == 0
}

// Keep index I/O, including the final atomic rename, relative to one opened
// directory. A displaced private catalog cannot redirect publication to QQ.
func (m *Manager) openIndexRoot() (*os.Root, error) {
	if err := m.verifyPrivateCatalog(); err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(m.root)
	if err != nil {
		return nil, err
	}
	if m.privateIdentity != nil {
		info, err := dir.Stat(".")
		if err != nil || !os.SameFile(info, m.privateIdentity[1]) {
			dir.Close()
			return nil, fmt.Errorf("Tencent Map API catalog identity changed")
		}
	}
	return dir, nil
}

func (m *Manager) readIndex() (installationIndex, error) {
	index := installationIndex{Version: 1, Entries: []Entry{}}
	if m.missing {
		return index, nil
	}
	dir, err := m.openIndexRoot()
	if err != nil {
		return index, err
	}
	defer dir.Close()
	info, err := dir.Lstat("index.json")
	if os.IsNotExist(err) {
		return index, nil
	}
	if err != nil {
		return index, fmt.Errorf("read plugin index: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return index, fmt.Errorf("plugin index must be a regular file smaller than 8 MiB")
	}
	file, err := dir.Open("index.json")
	if err != nil {
		return index, fmt.Errorf("read plugin index: %w", err)
	}
	defer file.Close()
	if actual, err := file.Stat(); err != nil || !os.SameFile(info, actual) {
		return index, fmt.Errorf("plugin index changed while opening")
	}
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
		if m.privateIdentity != nil && entry.Name != tencentMapName {
			return index, fmt.Errorf("unexpected entry in Tencent Map API catalog")
		}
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
	dir, err := m.openIndexRoot()
	if err != nil {
		return err
	}
	defer dir.Close()
	path := ".index-" + rand.Text() + ".json"
	file, err := dir.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("stage plugin index: %w", err)
	}
	defer dir.Remove(path)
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
	if err := dir.Rename(path, "index.json"); err != nil {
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
		if m.apiMap != nil && entry.Name == tencentMapName {
			continue
		}
		installed, err := m.inspect(entry)
		if err != nil {
			installed = Installed{Entry: entry, Error: err.Error()}
		}
		out = append(out, installed)
	}
	if m.apiMap != nil {
		selected, err := m.apiMap.List()
		if err != nil {
			selected = []Installed{{Entry: Entry{Name: tencentMapName}, Error: "Tencent Map API catalog is unreadable"}}
		}
		out = append(out, selected...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Entry.Name < out[j].Entry.Name })
	return out, nil
}

func (m *Manager) Get(name string) (Installed, error) {
	if catalog := m.catalogFor(name); catalog != m {
		return catalog.Get(name)
	}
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
	if err := m.validateCatalogBundle(bundle); err != nil {
		return out, err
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
	return bundle.Manifest.Credential != nil || len(bundle.MCPServers) != 0 || len(bundle.Hooks.PreToolUse) != 0 || len(bundle.Hooks.PostToolUse) != 0
}

func (m *Manager) Enable(name string, enabled bool) error {
	if catalog := m.catalogFor(name); catalog != m {
		return catalog.Enable(name, enabled)
	}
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
	if catalog := m.catalogFor(name); catalog != m {
		return catalog.Remove(name)
	}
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
