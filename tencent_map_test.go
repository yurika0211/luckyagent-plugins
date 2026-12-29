package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTencentMapDeclarativeOnly(t *testing.T) {
	fixture, err := os.ReadFile("examples/tencent-map/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := m.Install(ctx, "examples/tencent-map", InstallOptions{Trust: true})
	if err != nil || !item.Entry.Enabled || !item.Entry.Trusted || len(item.Bundle.MCPServers) != 0 {
		t.Fatalf("managed bundle: %v", err)
	}
	replacement := t.TempDir()
	replaceManifest := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(replacement, "plugin.json"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	replaceManifest(strings.Replace(string(fixture), "0.2.0", "0.2.1", 1))
	if _, err := m.Install(ctx, replacement, InstallOptions{Replace: true, Trust: true, ExpectedDigest: item.Entry.Digest}); err == nil {
		t.Fatal("unexpected digest accepted")
	}
	old, err := m.Get("tencent-map")
	if err != nil || old.Entry.Digest != item.Entry.Digest || !old.Entry.Enabled {
		t.Fatal("installation changed on a digest mismatch")
	}
	replaceManifest(strings.Replace(string(fixture), "\"name\": \"tencent-map\"", "\"name\": \"another-plugin\"", 1))
	if _, err := Read(replacement); err == nil {
		t.Fatal("another plugin requested Tencent Map's broker")
	}
	replaceManifest(strings.Replace(string(fixture), "\"name\": \"tencent-map\",", "\"name\": \"tencent-map\", \"mcpServers\":{\"legacy\":{\"type\":\"stdio\",\"command\":\"/bin/false\"}},", 1))
	if _, err := Read(replacement); err == nil {
		t.Fatal("trusted Tencent Map requirements accepted an executable transport")
	}
}
