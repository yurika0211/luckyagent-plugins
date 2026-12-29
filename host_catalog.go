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
	if !filepath.IsAbs(home) {
		return nil, fmt.Errorf("plugin runtime home must be absolute")
	}
	profile := os.Getenv(TencentMapCatalogEnv)
	if profile != "" && profile != "api" {
		return nil, fmt.Errorf("invalid Tencent Map catalog selection")
	}
	manager, err := NewManager(filepath.Join(home, "plugins"))
	if err != nil {
		return nil, err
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
	for _, dir := range []string{filepath.Dir(privateRoot), privateRoot, filepath.Join(privateRoot, "bundles")} {
		if err := ensureDirectory(dir); err != nil {
			return nil, err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			return nil, fmt.Errorf("Tencent Map API catalog requires private directories")
		}
	}
	manager.apiMap, err = NewManager(privateRoot)
	if err != nil {
		return nil, err
	}
	manager.apiMap.apiMapOnly = true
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
	if m.apiMapOnly && !tencentMapBrokerBundle(bundle) {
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
