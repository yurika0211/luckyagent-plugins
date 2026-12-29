package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoogleReadInstall(t *testing.T) {
	for _, tc := range []struct{ name, permission, purpose string }{
		{"gmail-managed", "google_gmail.read", "gmail-read"},
		{"google-calendar-managed", "google_calendar.read", "calendar-read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join("examples", tc.name)
			m := storeManager(t)
			item, err := m.Install(t.Context(), src, InstallOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if item.Entry.Enabled || item.Entry.Trusted || m.Enable(tc.name, true) == nil {
				t.Fatal("unreviewed broker was enabled")
			}
			digest := item.Entry.Digest
			_, err = m.Update(t.Context(), tc.name, InstallOptions{Trust: true, ExpectedDigest: digest})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Enable(tc.name, true); err != nil {
				t.Fatal(err)
			}
			item, err = m.Get(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if !item.Entry.Enabled || !item.Entry.Trusted || item.Entry.Digest != digest {
				t.Fatal("trusted snapshot was not enabled")
			}
			b := item.Bundle
			want := CredentialRequirement{Kind: "managed_http", Field: "access_token", Scope: tc.name, Service: tc.name, Purpose: tc.purpose, Permission: tc.permission}
			if b.Format != "lucky" || b.Manifest.Name != tc.name || b.Manifest.Credential == nil || *b.Manifest.Credential != want {
				t.Fatal("unexpected broker declaration")
			}
			if len(b.MCPServers)+len(b.Hooks.PreToolUse)+len(b.Hooks.PostToolUse)+len(b.Skills)+len(b.Commands)+len(b.Agents) != 0 {
				t.Fatal("broker contributed plugin code or prompts")
			}
		})
	}
}

func TestGoogleReadRejectsMixedBundles(t *testing.T) {
	for _, tc := range []struct{ name, permission, purpose, other string }{
		{"gmail-managed", "google_gmail.read", "gmail-read", "google-calendar-managed"},
		{"google-calendar-managed", "google_calendar.read", "calendar-read", "gmail-managed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("examples", tc.name, "plugin.json"))
			if err != nil {
				t.Fatal(err)
			}
			good := string(data)
			replace := func(key, old, value string) string {
				t.Helper()
				src := `"` + key + `": "` + old + `"`
				if !strings.Contains(good, src) {
					t.Fatalf("missing fixture field %s", key)
				}
				return strings.Replace(good, src, `"`+key+`": "`+value+`"`, 1)
			}
			check := func(name, doc string) {
				t.Helper()
				root := t.TempDir()
				storeWrite(t, filepath.Join(root, "plugin.json"), doc)
				if _, err := Read(root); err == nil {
					t.Errorf("accepted %s", name)
				}
			}
			check("foreign name", replace("name", tc.name, "other"))
			check("other Google name", replace("name", tc.name, tc.other))
			check("wrong kind", replace("kind", "managed_http", "managed_mail"))
			check("wrong scope", replace("scope", tc.name, tc.other))
			check("wrong service", replace("service", tc.name, tc.other))
			check("wrong purpose", replace("purpose", tc.purpose, "write"))
			check("write", replace("permission", tc.permission, "google.write"))
			status := replace("permission", tc.permission, "http.read_status")
			check("status fallback", status)
			status = strings.Replace(status, `"name": "`+tc.name+`"`, `"name": "other"`, 1)
			check("reserved service on generic plugin", strings.Replace(status, `"scope": "`+tc.name+`"`, `"scope": "other"`, 1))
			check("reserved scope on generic plugin", strings.Replace(status, `"service": "`+tc.name+`"`, `"service": "other"`, 1))
			check("different credential", replace("field", "access_token", "refresh_token"))
			check("missing requirement", `{"name":"`+tc.name+`","version":"1.0.0"}`)
			for _, extra := range []string{
				`"headers":{}`, `"credential_ref":"other"`, `"env":{"X":"synthetic"}`,
				`"field":"access_token"`, `"url":"https://example.invalid"`,
			} {
				check(extra, strings.Replace(good, `"kind"`, extra+`,"kind"`, 1))
			}
			for _, extra := range []string{
				`"env":{"X":"synthetic"}`, `"hooks":{"pre_tool_use":[{"command":"unused"}]}`,
				`"mcpServers":{"local":{"command":"unused","env":{"X":"synthetic"}}}`,
				`"mcp_servers":{"remote":{"url":"https://example.invalid","disabled":true}}`,
				`"commands":[]`, `"skills":[]`, `"agents":[]`,
			} {
				check(extra, strings.Replace(good, `"name"`, extra+`,"name"`, 1))
			}
			for _, dir := range []string{".codex-plugin", ".claude-plugin"} {
				root := t.TempDir()
				storeWrite(t, filepath.Join(root, dir, "plugin.json"), good)
				if _, err := Read(root); err == nil {
					t.Errorf("accepted %s format", dir)
				}
			}
			for path, content := range map[string]string{
				".mcp.json":           `{"local":{"command":"unused"}}`,
				"mcp.json":            `{"remote":{"url":"https://example.invalid"}}`,
				"hooks/hooks.json":    `{"post_tool_use":[{"command":"unused"}]}`,
				"agents/read.md":      "prompt",
				"commands/run.md":     "prompt",
				"skills/run/SKILL.md": "prompt",
			} {
				root := t.TempDir()
				storeWrite(t, filepath.Join(root, ".lucky-plugin", "plugin.json"), good)
				storeWrite(t, filepath.Join(root, path), content)
				if _, err := storeManager(t).Install(t.Context(), root, InstallOptions{Trust: true}); err == nil {
					t.Errorf("trusted installation accepted %s", path)
				}
			}
		})
	}
}
