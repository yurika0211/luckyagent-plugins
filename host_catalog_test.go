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

func TestTencentMapCatalogRejectsMixedIndex(t *testing.T) {
	t.Setenv(TencentMapCatalogEnv, "api")
	home := t.TempDir()
	api, err := NewHostManager(home)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	reviewer, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	review, err := reviewer.Install(ctx, "examples/tencent-map", InstallOptions{Trust: true})
	if err != nil {
		t.Fatal(err)
	}
	opts := InstallOptions{Trust: true, TencentMapAPI: true, ExpectedDigest: review.Entry.Digest, Replace: true}
	if _, err := api.Install(ctx, "examples/tencent-map", opts); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Install(ctx, "examples/starter", InstallOptions{Trust: true}); err != nil {
		t.Fatal(err)
	}
	idx, err := api.apiMap.readIndex()
	if err != nil {
		t.Fatal(err)
	}
	idx.Entries = append(idx.Entries, Entry{Name: "starter"})
	if err := api.apiMap.writeIndex(idx); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(TencentMapAPIRoot(home), "index.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	items, err := api.List()
	if err != nil || len(items) != 2 || items[0].Entry.Name != "starter" || items[0].Error != "" || items[1].Error == "" {
		t.Fatal("mixed catalog did not quarantine only Tencent Map")
	}
	if _, err := api.Get(tencentMapName); err == nil {
		t.Error("resolved a grant from a mixed private index")
	}
	if _, err := api.Install(ctx, "examples/tencent-map", opts); err == nil {
		t.Error("updated a mixed private index")
	}
	if err := api.Enable(tencentMapName, false); err == nil {
		t.Error("disabled in a mixed private index")
	}
	if err := api.Remove(tencentMapName); err == nil {
		t.Error("removed from a mixed private index")
	}
	if data, err := os.ReadFile(file); err != nil || !bytes.Equal(before, data) {
		t.Error("mixed index was modified")
	}
}

func TestTencentMapCatalogRejectsStaleManager(t *testing.T) {
	t.Setenv(TencentMapCatalogEnv, "api")
	home := t.TempDir()
	api, err := NewHostManager(home)
	if err != nil {
		t.Fatal(err)
	}
	dir := TencentMapAPIRoot(home)
	if err := os.Rename(dir, dir+".previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(api.Root(), dir); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := api.writeIndex(installationIndex{Entries: []Entry{{Name: tencentMapName, Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(api.Root(), "index.json")
	before, err := os.ReadFile(shared)
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Enable(tencentMapName, false); err == nil {
		t.Error("stale manager disabled a shared entry")
	}
	if err := api.Remove(tencentMapName); err == nil {
		t.Error("stale manager removed a shared entry")
	}
	if data, err := os.ReadFile(shared); err != nil || !bytes.Equal(before, data) {
		t.Error("stale manager modified the shared catalog")
	}
	if _, err := os.Lstat(filepath.Join(api.Root(), ".mutation.guard")); !os.IsNotExist(err) {
		t.Error("stale manager acquired a shared guard")
	}
}

func TestTencentMapCatalogDisallowsPrivateFlagOnUpdate(t *testing.T) {
	t.Setenv(TencentMapCatalogEnv, "")
	shared, err := NewHostManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := shared.Install(ctx, "examples/starter", InstallOptions{Trust: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := shared.Update(ctx, "starter", InstallOptions{TencentMapAPI: true, Trust: true}); err == nil {
		t.Fatal("private update flag was ignored")
	}
}

func TestTencentMapExistingCatalogDoesNotProvisionStorage(t *testing.T) {
	home := t.TempDir()
	t.Setenv(TencentMapCatalogEnv, "api")
	shared := filepath.Join(home, "plugins")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	view, err := OpenHostManager(home)
	if err != nil {
		t.Fatal(err)
	}
	if items, err := view.List(); err != nil || len(items) != 0 {
		t.Fatalf("uninstalled catalog: %v", err)
	}
	if _, err := view.Get(tencentMapName); err == nil {
		t.Fatal("resolved an absent installation")
	}
	if err := view.Remove(tencentMapName); err == nil {
		t.Fatal("missing installation was writable")
	}
	for _, path := range []string{filepath.Join(shared, "bundles"), filepath.Join(home, "runtime")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("catalog lookup created storage")
		}
	}
}
