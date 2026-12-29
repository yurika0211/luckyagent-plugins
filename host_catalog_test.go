package plugins

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTencentMapAPICatalogSeparatesSharedInstallation(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv(TencentMapCatalogEnv, "")
	shared, err := NewHostManager(home)
	if err != nil {
		t.Fatal(err)
	}
	legacy := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacy, "plugin.json"), []byte(
		"{\"name\":\"tencent-map\",\"version\":\"0.1.1\",\"mcpServers\":{\"tencent-map\":{\"command\":\"/bin/false\"}}}"), 0600); err != nil {
		t.Fatal(err)
	}
	oldMap, err := shared.Install(ctx, legacy, InstallOptions{Trust: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := shared.Install(ctx, "examples/starter", InstallOptions{Trust: true}); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(shared.Root(), "index.json")
	original, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	review, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reviewed, err := review.Install(ctx, "examples/tencent-map", InstallOptions{Trust: true})
	if err != nil {
		t.Fatal(err)
	}
	selectedInstall := InstallOptions{Trust: true, ExpectedDigest: reviewed.Entry.Digest, TencentMapAPI: true}
	if _, err := shared.Install(ctx, "examples/tencent-map", selectedInstall); err == nil {
		t.Fatal("shared process accepted the API installation flag")
	}
	if _, err := shared.Install(ctx, "examples/tencent-map", InstallOptions{Trust: true, Replace: true}); err == nil {
		t.Fatal("broker replaced the legacy shared installation")
	}
	t.Setenv(TencentMapCatalogEnv, "api")
	api, err := NewHostManager(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.Get("tencent-map"); err == nil {
		t.Fatal("missing API bundle fell back to the shared plugin")
	}
	if _, err := api.Install(ctx, legacy, InstallOptions{Trust: true, Replace: true}); err == nil {
		t.Fatal("API operation replaced the shared Tencent Map bundle")
	}
	if _, err := api.Install(ctx, legacy, InstallOptions{Trust: true, ExpectedDigest: oldMap.Entry.Digest, TencentMapAPI: true}); err == nil {
		t.Fatal("legacy executable bundle accepted in the API catalog")
	}
	wrongDigest := selectedInstall
	wrongDigest.ExpectedDigest = oldMap.Entry.Digest
	if _, err := api.Install(ctx, "examples/tencent-map", wrongDigest); err == nil {
		t.Fatal("wrong digest accepted")
	}
	newMap, err := api.Install(ctx, "examples/tencent-map", selectedInstall)
	if err != nil || !newMap.Entry.Trusted || !newMap.Entry.Enabled || !tencentMapBrokerBundle(newMap.Bundle) {
		t.Fatalf("broker install: %v", err)
	}
	checkShared := func() {
		t.Helper()
		current, err := os.ReadFile(index)
		if err != nil || !bytes.Equal(current, original) {
			t.Fatal("shared index changed")
		}
		item, err := shared.Get("tencent-map")
		if err != nil || item.Entry != oldMap.Entry || len(item.Bundle.MCPServers) != 1 {
			t.Fatalf("legacy installation changed: %v", err)
		}
	}
	checkShared()
	items, err := api.List()
	if err != nil || len(items) != 2 || items[0].Entry.Name != "starter" || items[1].Entry.Digest != newMap.Entry.Digest {
		t.Fatalf("unexpected scoped catalog: %v", err)
	}
	if err := api.Enable("tencent-map", false); err != nil {
		t.Fatal(err)
	}
	item, err := api.Get("tencent-map")
	if err != nil || item.Entry.Enabled {
		t.Fatal("scoped disable did not take effect")
	}
	checkShared()
	if err := api.Remove("tencent-map"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Get("tencent-map"); err == nil {
		t.Fatal("removing the API plugin activated the shared one")
	}
	checkShared()
}

func TestTencentMapAPICatalogRejectsAliasedIndexRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv(TencentMapCatalogEnv, "api")
	dir := TencentMapAPIRoot(home)
	if err := os.Mkdir(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	if err := os.Symlink(destination, dir); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := NewHostManager(home); err == nil {
		t.Fatal("accepted an aliased private catalog")
	}
}
