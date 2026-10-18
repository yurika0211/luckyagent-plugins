package plugins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func storeFixture(t *testing.T, name string, executable bool) string {
	t.Helper()
	root := t.TempDir()
	manifest := fmt.Sprintf(`{"name":%q,"version":"1.0.0"}`, name)
	if executable {
		manifest = fmt.Sprintf(`{"name":%q,"version":"1.0.0","mcp_servers":{"demo":{"command":"never-execute-this-command"}}}`, name)
	}
	storeWrite(t, filepath.Join(root, "plugin.json"), manifest)
	storeWrite(t, filepath.Join(root, "skills", "review", "SKILL.md"), "---\nname: review\ndescription: Review changes\n---\nRead the diff.")
	return root
}

func storeWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func storeManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(filepath.Join(t.TempDir(), "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestInstallUsesIndependentImmutableSnapshot(t *testing.T) {
	m := storeManager(t)
	source := storeFixture(t, "review", false)
	storeWrite(t, filepath.Join(source, ".git", "config"), "private repository config")
	installed, err := m.Install(context.Background(), source, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !installed.Entry.Enabled || installed.Entry.Trusted || installed.Bundle == nil {
		t.Fatalf("unexpected install: %+v", installed)
	}
	if len(installed.Entry.Digest) != 64 || installed.Bundle.Root == source {
		t.Fatalf("snapshot not pinned: %+v", installed.Entry)
	}
	if _, err := os.Stat(filepath.Join(installed.Bundle.Root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("copied git metadata: %v", err)
	}
	storeWrite(t, filepath.Join(source, "skills", "review", "SKILL.md"), "Source changed.")
	listed, err := m.List()
	if err != nil || len(listed) != 1 || listed[0].Error != "" {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	if strings.Contains(listed[0].Bundle.Skills[0].Content, "Source changed") {
		t.Fatal("installed bundle follows mutable source")
	}
	if _, err := m.Install(context.Background(), source, InstallOptions{}); err == nil {
		t.Fatal("duplicate install replaced an existing plugin")
	}
}

func TestExecutionTrustIsDigestScopedAndDisabledStateSurvivesUpdate(t *testing.T) {
	m := storeManager(t)
	source := storeFixture(t, "external", true)
	installed, err := m.Install(context.Background(), source, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if installed.Entry.Enabled || installed.Entry.Trusted {
		t.Fatal("untrusted executable plugin was enabled")
	}
	if err := m.Enable("external", true); err == nil {
		t.Fatal("enabled an executable plugin without explicit trust")
	}
	trusted, err := m.Update(context.Background(), "external", InstallOptions{Trust: true})
	if err != nil || !trusted.Entry.Trusted || trusted.Entry.Enabled {
		t.Fatalf("trusted update should retain disabled state: %+v %v", trusted.Entry, err)
	}
	if err := m.Enable("external", true); err != nil {
		t.Fatal(err)
	}
	storeWrite(t, filepath.Join(source, "payload.txt"), "new executable snapshot")
	updated, err := m.Update(context.Background(), "external", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Entry.Digest == trusted.Entry.Digest || updated.Entry.Trusted || updated.Entry.Enabled {
		t.Fatalf("old execution trust transferred to new bytes: %+v", updated.Entry)
	}
	if _, err := os.Stat(trusted.Bundle.Root); err != nil {
		t.Fatalf("previous immutable snapshot was destroyed: %v", err)
	}
}

func TestUpdateRejectsIdentityChangeAndPreservesOldInstall(t *testing.T) {
	m := storeManager(t)
	source := storeFixture(t, "original", false)
	before, err := m.Install(context.Background(), source, InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	storeWrite(t, filepath.Join(source, "plugin.json"), `{"name":"renamed","version":"2.0.0"}`)
	if _, err := m.Update(context.Background(), "original", InstallOptions{}); err == nil {
		t.Fatal("update accepted a different plugin identity")
	}
	after, err := m.Get("original")
	if err != nil || after.Entry.Digest != before.Entry.Digest {
		t.Fatalf("failed update changed original installation: %+v %v", after, err)
	}
}

func TestListIsolatesTamperedBundleAndEnableVerifiesDigest(t *testing.T) {
	m := storeManager(t)
	first, err := m.Install(context.Background(), storeFixture(t, "first", false), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(context.Background(), storeFixture(t, "second", false), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	storeWrite(t, filepath.Join(first.Bundle.Root, "injected.txt"), "tampered")
	listed, err := m.List()
	if err != nil || len(listed) != 2 || listed[0].Error == "" || listed[1].Error != "" {
		t.Fatalf("per-entry verification = %+v, %v", listed, err)
	}
	if listed[0].Bundle != nil {
		t.Fatal("tampered bundle was made available for execution")
	}
	if err := m.Enable("first", true); err == nil {
		t.Fatal("enabled a tampered bundle")
	}
	if err := m.Enable("first", false); err != nil {
		t.Fatalf("could not disable a corrupt bundle: %v", err)
	}
	if err := m.Remove("first"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(first.Bundle.Root, "plugin.json")); err != nil {
		t.Fatalf("uninstall destroyed a snapshot that a running host may still need: %v", err)
	}
	listed, err = m.List()
	if err != nil || len(listed) != 1 || listed[0].Entry.Name != "second" {
		t.Fatalf("remove affected sibling: %+v, %v", listed, err)
	}
}

func TestUninstallRetainsSnapshotForRunningHost(t *testing.T) {
	m := storeManager(t)
	installed, err := m.Install(context.Background(), storeFixture(t, "running", true), InstallOptions{Trust: true})
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(installed.Bundle.Root, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("running"); err != nil {
		t.Fatal(err)
	}
	listed, err := m.List()
	if err != nil || len(listed) != 0 {
		t.Fatalf("uninstalled plugin still registered: %+v, %v", listed, err)
	}
	after, err := os.ReadFile(filepath.Join(installed.Bundle.Root, "plugin.json"))
	if err != nil || string(before) != string(after) {
		t.Fatalf("active runtime lost its pinned snapshot: %v", err)
	}
	if err := m.Enable("running", true); err == nil {
		t.Fatal("uninstalled plugin could be enabled without registration")
	}
}

func TestInstallRejectsUnsafeSourcesAndSymlinks(t *testing.T) {
	m := storeManager(t)
	for _, source := range []string{"http://example.com/p.git", "ssh://example.com/p.git", "git@example.com:p.git", "https://user:secret@example.com/p.git", "https://example.com/p.git?token=secret", "https://example.com/p.git#ref"} {
		if _, err := m.Install(context.Background(), source, InstallOptions{}); err == nil {
			t.Errorf("accepted unsafe Git source %q", source)
		}
	}
	source := storeFixture(t, "safe", false)
	for _, subdir := range []string{"../private", "/tmp", "a/../../private", `a\..\private`} {
		if _, err := m.Install(context.Background(), source, InstallOptions{Subdir: subdir}); err == nil {
			t.Errorf("accepted escaped subdirectory %q", subdir)
		}
	}
	if _, err := m.Install(context.Background(), source, InstallOptions{Ref: "v1.0.0"}); err == nil {
		t.Fatal("local directory falsely claimed a Git ref")
	}
	if err := os.Symlink(filepath.Join(source, "plugin.json"), filepath.Join(source, "alias.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := m.Install(context.Background(), source, InstallOptions{}); err == nil {
		t.Fatal("accepted a symlink in copied bundle")
	}
}

func TestInstallLimitsAndCrossProcessLock(t *testing.T) {
	m := storeManager(t)
	source := storeFixture(t, "limited", false)
	large, err := os.Create(filepath.Join(source, "oversized.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := large.Truncate(maxBundleBytes + 1); err != nil {
		large.Close()
		t.Fatal(err)
	}
	large.Close()
	if _, err := m.Install(context.Background(), source, InstallOptions{}); err == nil {
		t.Fatal("accepted oversized bundle")
	}
	if err := os.Mkdir(filepath.Join(m.Root(), ".mutation.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(context.Background(), source, InstallOptions{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected conservative busy error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.Root(), ".mutation.lock")); err != nil {
		t.Fatal("manager deleted another process's lock")
	}
}

func TestHTTPSGitInstallPinsRevisionWithoutAmbientGitConfiguration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX git command shim")
	}
	tools := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git.log")
	script := `#!/bin/sh
set -eu
test -z "${GIT_CONFIG_COUNT-}"
test "$GIT_TERMINAL_PROMPT" = 0
printf '%s\n' "$@" >> "$PLUGIN_TEST_LOG"
operation=''
for arg do
  case "$arg" in clone|rev-parse|checkout) operation="$arg";; esac
  destination="$arg"
done
case "$operation" in
 clone) mkdir -p "$destination"; printf '%s' '{"name":"remote","version":"1.0.0"}' > "$destination/plugin.json";;
 rev-parse) printf '%s\n' 0123456789abcdef0123456789abcdef01234567;;
 checkout) :;;
 *) exit 2;;
esac
`
	gitPath := filepath.Join(tools, "git")
	if err := os.WriteFile(gitPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PLUGIN_TEST_LOG", logPath)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", "/malicious/hooks")
	m := storeManager(t)
	installed, err := m.Install(context.Background(), "https://example.com/bundle.git", InstallOptions{Ref: "v1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if installed.Entry.Revision != "0123456789abcdef0123456789abcdef01234567" || installed.Entry.Ref != "v1.0.0" {
		t.Fatalf("unpinned Git installation: %+v", installed.Entry)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"--no-recurse-submodules", "core.hooksPath=" + os.DevNull, "credential.helper=", "protocol.file.allow=never", "protocol.ext.allow=never", "v1.0.0^{commit}"} {
		if !strings.Contains(string(log), required) {
			t.Errorf("Git operation lacks %q", required)
		}
	}
}
