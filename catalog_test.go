package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarketplaceResolvesLocalAndRejectsEscape(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "marketplace.json")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"name":"local","plugins":[{"name":"hello","source":"./examples/hello","description":"Review changes"}]}`)
	entries, err := SearchMarketplace(context.Background(), file, "review")
	if err != nil || len(entries) != 1 || entries[0].Source != filepath.Join(dir, "examples", "hello") {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
	write(`{"name":"local","plugins":[{"name":"escape","source":"../private"}]}`)
	if _, err := SearchMarketplace(context.Background(), file, ""); err == nil {
		t.Fatal("accepted escaped catalog source")
	}
}

func TestMarketplaceRejectsUnsafePathsAndUninstallableGitURLs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "marketplace.json")
	cases := []MarketplaceEntry{
		{Name: "bad", Source: `C:\private\plugin`},
		{Name: "bad", Source: `..\private`},
		{Name: "bad", Source: "within/../plugin"},
		{Name: "bad", Source: "https://example.com/plugin.git?access_token=secret"},
		{Name: "bad", Source: "https://example.com/plugin.git?"},
		{Name: "bad", Source: "https://example.com/plugin.git#main"},
		{Name: "bad", Source: "https://example.com/plugin.git#"},
		{Name: "bad", Source: "https://user:secret@example.com/plugin.git"},
		{Name: "../../bad", Source: "./plugin"},
		{Name: "bad", Source: "./plugin", Ref: "v1.0.0"},
		{Name: "bad", Source: "https://example.com/plugin.git", Subdir: "../outside"},
	}
	for _, entry := range cases {
		data, err := json.Marshal(Marketplace{Name: "test", Plugins: []MarketplaceEntry{entry}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := SearchMarketplace(context.Background(), file, ""); err == nil {
			t.Errorf("accepted unsafe marketplace entry: %+v", entry)
		}
	}
}

func TestMarketplaceRejectsSymlinkCatalogAndSource(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	file := filepath.Join(dir, "marketplace.json")
	if err := os.WriteFile(file, []byte(`{"name":"test","plugins":[{"name":"escape","source":"./alias"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "alias")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := SearchMarketplace(context.Background(), file, ""); err == nil {
		t.Fatal("catalog source escaped through a symlink")
	}
	alias := filepath.Join(dir, "catalog-alias.json")
	if err := os.Symlink(file, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := SearchMarketplace(context.Background(), alias, ""); err == nil {
		t.Fatal("accepted a symlink as the catalog location")
	}
}

func TestCommandExpansionPreservesLiteralArguments(t *testing.T) {
	p := Prompt{Content: "---\ndescription: Review\n---\nReview $ARGUMENTS"}
	if got := ExpandCommand(p, "$(touch /tmp/should-not-exist)"); got != "Review $(touch /tmp/should-not-exist)" {
		t.Fatal(got)
	}
	if got := ExpandCommand(Prompt{Content: "Read"}, "x"); !strings.Contains(got, "User arguments:\nx") {
		t.Fatal(got)
	}
}
