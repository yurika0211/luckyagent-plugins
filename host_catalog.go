package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const TencentMapCatalogEnv = "LUCKYAGENT_TENCENT_MAP_CATALOG"
const tencentMapName = "tencent-map"
const tencentMapPermission = "tencent_map.read"

// TencentMapAPIRoot lives inside the host's private runtime storage. The
// ordinary plugin catalog and its shared bundles are independent of this root.
func TencentMapAPIRoot(home string) string {
	return filepath.Join(home, "runtime", "tencent-map-api-catalog")
}

func UsesTencentMapAPICatalog() bool {
	return os.Getenv(TencentMapCatalogEnv) == "api"
}

// NewHostManager selects the small API catalog only in a host process
// explicitly configured for it. Neither plugin manifests nor request inputs
// can select a catalog or inject a path.
func NewHostManager(home string) (*Manager, error) {
	return hostManager(home, true)
}

// OpenHostManager selects existing installations without creating storage
// during Agent construction or grant resolution. Only the provisioning manager
// may provision a missing API catalog.
func OpenHostManager(home string) (*Manager, error) {
	return hostManager(home, false)
}

func hostManager(home string, create bool) (*Manager, error) {
	if !filepath.IsAbs(home) {
		return nil, fmt.Errorf("plugin runtime home must be absolute")
	}
	profile := os.Getenv(TencentMapCatalogEnv)
	if profile != "" && profile != "api" {
		return nil, fmt.Errorf("invalid Tencent Map catalog selection")
	}
	shared := filepath.Join(home, "plugins")
	var manager *Manager
	if create {
		var err error
		manager, err = NewManager(shared)
		if err != nil {
			return nil, err
		}
	} else {
		info, err := os.Lstat(shared)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("invalid shared plugin directory")
		}
		resolved, err := filepath.EvalSymlinks(shared)
		if err != nil {
			return nil, err
		}
		manager = &Manager{root: resolved}
	}
	manager.hostCatalog = true
	if profile == "" {
		return manager, nil
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(home))
	if err != nil {
		return nil, fmt.Errorf("resolve private catalog home: %w", err)
	}
	privateRoot := TencentMapAPIRoot(resolved)
	// An unavailable private slot still shadows the legacy installation.
	// Do not suppress unrelated shared plugins when reading this catalog.
	private := &Manager{root: privateRoot, privateIdentity: new([3]os.FileInfo)}
	manager.apiMap = private
	for i, dir := range privateDirs(privateRoot) {
		if create {
			if err := ensureDirectory(dir); err != nil {
				return nil, err
			}
		}
		info, err := os.Lstat(dir)
		if err != nil || !privateDirectory(info) {
			if create {
				return nil, fmt.Errorf("Tencent Map API catalog requires private directories")
			}
			private.missing = os.IsNotExist(err)
			return manager, nil
		}
		private.privateIdentity[i] = info
	}
	if err := private.verifyPrivateCatalog(); err != nil {
		return nil, err
	}
	return manager, nil
}

func tencentMapBrokerBundle(bundle *Bundle) bool {
	if bundle == nil || bundle.Manifest.Name != tencentMapName {
		return false
	}
	requirement := bundle.Manifest.Credential
	return requirement != nil && requirement.Permission == tencentMapPermission
}

func (m *Manager) catalogFor(name string) *Manager {
	if m.apiMap != nil && name == tencentMapName {
		return m.apiMap
	}
	return m
}

func (m *Manager) validateCatalogBundle(bundle *Bundle) error {
	if m.privateIdentity != nil && !tencentMapBrokerBundle(bundle) {
		return fmt.Errorf("Tencent Map API catalog accepts only the declarative Tencent Map broker")
	}
	if m.apiMap != nil && bundle.Manifest.Name == tencentMapName {
		return fmt.Errorf("Tencent Map is managed in the API-only catalog")
	}
	if m.hostCatalog && tencentMapBrokerBundle(bundle) {
		return fmt.Errorf("install the Tencent Map broker in the API-only catalog with a reviewed digest")
	}
	return nil
}

func privateDirs(root string) [3]string {
	return [3]string{filepath.Dir(root), root, filepath.Join(root, "bundles")}
}

func privateDirectory(info os.FileInfo) bool {
	return info.IsDir() && (runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0)
}

// A retained manager must not acquire another catalog's guard or follow a
// directory replacement. A new host selection is required after relocation.
func (m *Manager) verifyPrivateCatalog() error {
	if m.privateIdentity == nil {
		return nil
	}
	for i, path := range privateDirs(m.root) {
		current, err := os.Lstat(path)
		if m.privateIdentity[i] == nil || err != nil || !privateDirectory(current) || !os.SameFile(current, m.privateIdentity[i]) {
			return fmt.Errorf("Tencent Map API catalog directory changed")
		}
	}
	return nil
}
