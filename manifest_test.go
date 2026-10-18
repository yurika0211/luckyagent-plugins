package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeManifestFixture(t *testing.T, root, path, content string) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func manifestJSON(t *testing.T, fields map[string]any) string {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReadManifestFormatsAndPriority(t *testing.T) {
	for _, tc := range []struct{ file, format string }{
		{".lucky-plugin/plugin.json", "lucky"}, {"plugin.json", "lucky"},
		{".codex-plugin/plugin.json", "codex"}, {".claude-plugin/plugin.json", "claude"},
	} {
		t.Run(tc.format+tc.file, func(t *testing.T) {
			root := t.TempDir()
			writeManifestFixture(t, root, tc.file, `{"name":"demo-plugin","version":"1.2.3-beta.1+build.9"}`)
			bundle, err := Read(root)
			if err != nil {
				t.Fatal(err)
			}
			if bundle.Format != tc.format || bundle.Manifest.Name != "demo-plugin" || bundle.Root != root {
				t.Fatalf("bundle = %#v", bundle)
			}
		})
	}
	root := t.TempDir()
	writeManifestFixture(t, root, ".claude-plugin/plugin.json", `{"name":"claude","version":"1.0.0"}`)
	writeManifestFixture(t, root, "plugin.json", `{"name":"root","version":"1.0.0"}`)
	writeManifestFixture(t, root, ".lucky-plugin/plugin.json", `{"name":"preferred","version":"1.0.0"}`)
	bundle, err := Read(root)
	if err != nil || bundle.Manifest.Name != "preferred" {
		t.Fatalf("preferred manifest: %#v, %v", bundle, err)
	}
	writeManifestFixture(t, root, ".lucky-plugin/plugin.json", `{`)
	if _, err := Read(root); err == nil {
		t.Fatal("invalid preferred manifest was silently skipped")
	}
}

func TestReadRejectsInvalidIdentity(t *testing.T) {
	for _, name := range []string{"", "UpperCase", "../escape", "has_underscore", "-leading", "trailing-", "double--hyphen", strings.Repeat("a", 49)} {
		t.Run("name/"+name, func(t *testing.T) {
			root := t.TempDir()
			writeManifestFixture(t, root, "plugin.json", manifestJSON(t, map[string]any{"name": name, "version": "1.0.0"}))
			if _, err := Read(root); err == nil || !strings.Contains(err.Error(), "name") {
				t.Fatalf("name %q: %v", name, err)
			}
		})
	}
	for _, version := range []string{"", "1", "v1.0.0", "01.2.3", "1.2.3-01", "1.2.3-", "1.2.3+x..y", "1.0.0; echo hi"} {
		t.Run("version/"+version, func(t *testing.T) {
			root := t.TempDir()
			writeManifestFixture(t, root, "plugin.json", manifestJSON(t, map[string]any{"name": "demo", "version": version}))
			if _, err := Read(root); err == nil || !strings.Contains(err.Error(), "version") {
				t.Fatalf("version %q: %v", version, err)
			}
		})
	}
}

func TestReadDiscoversResources(t *testing.T) {
	root := t.TempDir()
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0"}`)
	writeManifestFixture(t, root, "skills/weather/SKILL.md", "# Weather\nRead me")
	writeManifestFixture(t, root, "skills/weather/reference.md", "not a second skill")
	writeManifestFixture(t, root, "commands/review.md", "Review $ARGUMENTS")
	writeManifestFixture(t, root, "commands/db/check.md", "Check database")
	writeManifestFixture(t, root, "commands/ignore.txt", "ignore")
	writeManifestFixture(t, root, "agents/reviewer.md", "Review the code")
	bundle, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Skills) != 1 || bundle.Skills[0].Name != "weather" || bundle.Skills[0].Path != filepath.Join(root, "skills/weather/SKILL.md") || bundle.Skills[0].Content != "# Weather\nRead me" {
		t.Fatalf("skills = %#v", bundle.Skills)
	}
	if len(bundle.Commands) != 2 || bundle.Commands[0].Name != "db/check" || bundle.Commands[1].Name != "review" {
		t.Fatalf("commands = %#v", bundle.Commands)
	}
	if len(bundle.Agents) != 1 || bundle.Agents[0].Name != "reviewer" {
		t.Fatalf("agents = %#v", bundle.Agents)
	}
}

func TestReadCustomResourcePaths(t *testing.T) {
	root := t.TempDir()
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","skills":["custom-skills/a","custom-skills/b/SKILL.md"],"commands":"prompts/do.md","agents":[]}`)
	writeManifestFixture(t, root, "custom-skills/a/SKILL.md", "a")
	writeManifestFixture(t, root, "custom-skills/b/SKILL.md", "b")
	writeManifestFixture(t, root, "prompts/do.md", "do")
	writeManifestFixture(t, root, "agents/ignored.md", "ignored")
	bundle, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Skills) != 2 || len(bundle.Commands) != 1 || bundle.Commands[0].Name != "do" || len(bundle.Agents) != 0 {
		t.Fatalf("bundle = %#v", bundle)
	}
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","commands":"missing"}`)
	if _, err := Read(root); err == nil {
		t.Fatal("missing explicit resource accepted")
	}
}

func TestReadRejectsDuplicateResourceNames(t *testing.T) {
	root := t.TempDir()
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","skills":["one","two"]}`)
	writeManifestFixture(t, root, "one/a/SKILL.md", "a")
	writeManifestFixture(t, root, "two/a/SKILL.md", "b")
	if _, err := Read(root); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("collision = %v", err)
	}
}

func TestReadMCPInlineAndRootExpansion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugin with spaces")
	writeManifestFixture(t, root, "plugin.json", `{
		"name":"demo","version":"1.0.0",
		"mcpServers":{
			"local":{"type":"stdio","command":"node","args":["${CLAUDE_PLUGIN_ROOT}/server.js"],"env":{"ASSET":"${CODEX_PLUGIN_ROOT}/data"},"cwd":"${LUCKY_PLUGIN_ROOT}","timeoutSeconds":25},
			"remote":{"type":"http","url":"https://example.invalid/mcp","credentialRef":"remote-key","disabled":true}
		}
	}`)
	bundle, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	local, remote := bundle.MCPServers["local"], bundle.MCPServers["remote"]
	if local.Transport != "stdio" || local.Command != "node" || local.Args[0] != root+"/server.js" || local.Env["ASSET"] != root+"/data" || local.CWD != root || local.TimeoutSeconds != 25 {
		t.Fatalf("local = %#v", local)
	}
	if remote.Transport != "http" || remote.CredentialRef != "remote-key" || !remote.Disabled {
		t.Fatalf("remote = %#v", remote)
	}
	if _, err := os.Stat(filepath.Join(root, "executed")); !os.IsNotExist(err) {
		t.Fatal("reading a bundle must not execute or connect")
	}
}

func TestReadMCPFilesAndDefaultPriority(t *testing.T) {
	for _, name := range []string{".mcp.json", "mcp.json", "config/custom.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			manifest := map[string]any{"name": "demo", "version": "1.0.0"}
			if strings.HasPrefix(name, "config/") {
				manifest["mcpServers"] = name
			}
			writeManifestFixture(t, root, "plugin.json", manifestJSON(t, manifest))
			writeManifestFixture(t, root, name, `{"mcpServers":{"local":{"command":"never-execute-me","args":["--invalid"]}}}`)
			bundle, err := Read(root)
			if err != nil {
				t.Fatal(err)
			}
			if bundle.MCPServers["local"].CWD != root || bundle.MCPServers["local"].Transport != "stdio" {
				t.Fatalf("MCP = %#v", bundle.MCPServers)
			}
		})
	}
	root := t.TempDir()
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0"}`)
	writeManifestFixture(t, root, ".mcp.json", `{"preferred":{"command":"echo"}}`)
	writeManifestFixture(t, root, "mcp.json", `{"ignored":{"command":"echo"}}`)
	bundle, err := Read(root)
	if err != nil || len(bundle.MCPServers) != 1 || bundle.MCPServers["preferred"].Command != "echo" {
		t.Fatalf("MCP priority: %#v, %v", bundle, err)
	}
}

func TestReadRejectsUnsupportedMCPCapabilities(t *testing.T) {
	for _, server := range []string{
		`{"type":"sse","url":"https://example.invalid"}`,
		`{"type":"http","url":"https://example.invalid","headers":{}}`,
		`{"type":"http","url":"https://example.invalid","oauth":true}`,
		`{"type":"http","url":"https://user:pass@example.invalid"}`,
		`{"type":"http","url":"https://example.invalid","command":"node"}`,
		`{"type":"stdio","command":"node","transport":"stdio"}`,
		`{"command":"node","timeout_seconds":-1}`,
		`{"command":"node","args":"--wrong"}`,
		`{"command":"../escape"}`,
		`{"command":"node","cwd":"../escape"}`,
		`{"command":"node","cwd":"${CLAUDE_PLUGIN_ROOT}/../escape"}`,
	} {
		t.Run(server, func(t *testing.T) {
			root := t.TempDir()
			writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","mcpServers":{"bad":`+server+`}}`)
			if _, err := Read(root); err == nil {
				t.Fatalf("unsupported MCP config accepted: %s", server)
			}
		})
	}
}

func TestReadNativeHooks(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugin's space")
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","hooks":"hooks/policy.json"}`)
	writeManifestFixture(t, root, "scripts/check.py", "raise SystemExit('must not run')")
	writeManifestFixture(t, root, "hooks/policy.json", `{"pre_tool_use":[{"match":["terminal"],"sources":["cli"],"script":"${LUCKY_PLUGIN_ROOT}/scripts/check.py"}],"post_tool_use":[{"command":"python \"${CLAUDE_PLUGIN_ROOT}/scripts/check.py\""}]}`)
	bundle, err := Read(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Hooks.PreToolUse) != 1 || bundle.Hooks.PreToolUse[0].Script != root+"/scripts/check.py" || !reflect.DeepEqual(bundle.Hooks.PreToolUse[0].Match, []string{"terminal"}) {
		t.Fatalf("hooks = %#v", bundle.Hooks)
	}
	if bundle.Hooks.PostToolUse[0].Command != `python "`+root+`/scripts/check.py"` {
		t.Fatalf("quoted command = %q", bundle.Hooks.PostToolUse[0].Command)
	}
}

func TestReadDefaultHooksFileAndInlineHooks(t *testing.T) {
	for _, inline := range []bool{false, true} {
		root := t.TempDir()
		manifest := map[string]any{"name": "demo", "version": "1.0.0"}
		if inline {
			manifest["hooks"] = map[string]any{"pre_tool_use": []any{map[string]any{"command": "printf '{\"decision\":\"allow\"}'"}}}
		}
		writeManifestFixture(t, root, "plugin.json", manifestJSON(t, manifest))
		if !inline {
			writeManifestFixture(t, root, "hooks/hooks.json", `{"hooks":{"pre_tool_use":[{"command":"never-execute-me"}]}}`)
		}
		bundle, err := Read(root)
		if err != nil || len(bundle.Hooks.PreToolUse) != 1 {
			t.Fatalf("inline=%v: %#v, %v", inline, bundle, err)
		}
	}
}

func TestReadRejectsIncompatibleHooks(t *testing.T) {
	for _, format := range []string{"codex", "claude"} {
		for _, defaultFile := range []bool{false, true} {
			root := t.TempDir()
			manifest := map[string]any{"name": "demo", "version": "1.0.0"}
			hooks := map[string]any{"PreToolUse": []any{map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": "echo '{}'"}}}}}
			if !defaultFile {
				manifest["hooks"] = hooks
			}
			writeManifestFixture(t, root, "."+format+"-plugin/plugin.json", manifestJSON(t, manifest))
			if defaultFile {
				writeManifestFixture(t, root, "hooks/hooks.json", manifestJSON(t, map[string]any{"hooks": hooks}))
			}
			if _, err := Read(root); err == nil || !strings.Contains(err.Error(), "protocol") {
				t.Fatalf("%s hooks accepted: %v", format, err)
			}
		}
	}
	for _, hooks := range []string{
		`{"SessionStart":[]}`, `{"PreToolUse":[]}`,
		`{"pre_tool_use":[{"command":"echo","script":"x.py"}]}`,
		`{"pre_tool_use":[{}]}`, `{"pre_tool_use":[{"command":"echo","timeout":5}]}`,
		`{"pre_tool_use":[{"script":"../escape"}]}`,
	} {
		root := t.TempDir()
		writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","hooks":`+hooks+`}`)
		if _, err := Read(root); err == nil {
			t.Fatalf("invalid native hooks accepted: %s", hooks)
		}
	}
}

func TestReadRejectsUnsupportedExecutionSurfaces(t *testing.T) {
	for _, key := range []string{"lspServers", "apps", "oauth", "entrypoint", "tools", "unknownExecution"} {
		root := t.TempDir()
		writeManifestFixture(t, root, "plugin.json", manifestJSON(t, map[string]any{"name": "demo", "version": "1.0.0", key: map[string]any{"some": "value"}}))
		if _, err := Read(root); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("%s: %v", key, err)
		}
	}
}

func TestReadRejectsMalformedOrAmbiguousJSON(t *testing.T) {
	for _, content := range []string{
		`null`, `[]`, `{"name":"demo","name":"other","version":"1.0.0"}`,
		`{"name":"demo","version":"1.0.0"} {}`,
		`{"name":"demo","version":"1.0.0","mcpServers":{"x":{"command":"node","command":"python"}}}`,
		`{"name":"demo","version":"1.0.0","hooks":{"pre_tool_use":[{"command":"echo","command":"python"}]}}`,
		`{"name":"demo","version":"1.0.0","skills":42}`,
		`{"name":"demo","version":"1.0.0","agents":[1]}`,
	} {
		root := t.TempDir()
		writeManifestFixture(t, root, "plugin.json", content)
		if _, err := Read(root); err == nil {
			t.Fatalf("invalid manifest accepted: %s", content)
		}
	}
}

func TestReadRejectsPathTraversalAndSymlinks(t *testing.T) {
	for _, path := range []string{"../outside", "foo/../bar", "foo\\..\\bar", "/outside", "C:\\outside", "//server/share"} {
		root := t.TempDir()
		writeManifestFixture(t, root, "plugin.json", manifestJSON(t, map[string]any{"name": "demo", "version": "1.0.0", "skills": path}))
		if _, err := Read(root); err == nil {
			t.Fatalf("traversal path accepted: %s", path)
		}
	}
	root, outside := t.TempDir(), t.TempDir()
	writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0"}`)
	writeManifestFixture(t, outside, "secret.md", "secret")
	if err := os.MkdirAll(filepath.Join(root, "commands"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "commands/leak.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Read(root); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("resource symlink accepted: %v", err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(alias); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("root symlink accepted: %v", err)
	}
}

func TestReadRejectsSymlinkManifestAndReferencedConfig(t *testing.T) {
	for _, resource := range []string{"manifest", "mcp", "hooks"} {
		root, outside := t.TempDir(), t.TempDir()
		writeManifestFixture(t, outside, "config.json", `{"name":"demo","version":"1.0.0"}`)
		var dest string
		switch resource {
		case "manifest":
			dest = "plugin.json"
		case "mcp":
			dest = "mcp.json"
			writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","mcpServers":"mcp.json"}`)
		case "hooks":
			dest = "hooks.json"
			writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0","hooks":"hooks.json"}`)
		}
		if err := os.Symlink(filepath.Join(outside, "config.json"), filepath.Join(root, dest)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := Read(root); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("%s symlink accepted: %v", resource, err)
		}
	}
}

func TestExpandShellRootPreservesQuotes(t *testing.T) {
	root := `/tmp/plugin with spaces'and"quotes$and` + "`ticks"
	for _, tc := range []struct{ input, want string }{
		{`python "${CLAUDE_PLUGIN_ROOT}/scripts/x.py"`, `python "/tmp/plugin with spaces'and\"quotes\$and\` + "`ticks" + `/scripts/x.py"`},
		{`python ${CODEX_PLUGIN_ROOT}/scripts/x.py`, `python '/tmp/plugin with spaces'\''and"quotes$and` + "`ticks" + `'/scripts/x.py`},
		{`python '${LUCKY_PLUGIN_ROOT}/scripts/x.py'`, `python '/tmp/plugin with spaces'\''and"quotes$and` + "`ticks" + `/scripts/x.py'`},
	} {
		if got := expandShellRoot(tc.input, root); got != tc.want {
			t.Errorf("%s\ngot  %s\nwant %s", tc.input, got, tc.want)
		}
	}
}

func TestReadRejectsNestedDuplicateAndNoncanonicalHookFields(t *testing.T) {
	for name, declaration := range map[string]string{
		"mcp environment": `"mcpServers":{"local":{"command":"node","env":{"POLICY":"safe","POLICY":"unsafe"}}}`,
		"nested metadata": `"interface":{"nested":[{"name":"one","name":"two"}]}`,
		"hook duplicate":  `"hooks":{"pre_tool_use":[{"command":"true","command":"false"}]}`,
		"hook case alias": `"hooks":{"pre_tool_use":[{"command":"true","COMMAND":"false"}]}`,
		"hook case field": `"hooks":{"pre_tool_use":[{"COMMAND":"true"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeManifestFixture(t, root, "plugin.json", `{"name":"demo","version":"1.0.0",`+declaration+`}`)
			if _, err := Read(root); err == nil {
				t.Fatal("ambiguous executable JSON accepted")
			}
		})
	}
}
