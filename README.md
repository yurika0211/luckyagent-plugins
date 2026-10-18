# LuckyAgent Plugins

Independent, standard-library-only Go module for declarative agent plugins.
Module: `github.com/yurika0211/luckyagent-plugins` (Go 1.25+).

This repository owns package validation, marketplace catalogs, immutable
installation snapshots and enable/trust state. LuckyAgent owns execution,
approvals, sessions, sandboxing, MCP connections and tool hooks. Installing or
inspecting a package never runs its scripts or starts its MCP servers.

## Use with LuckyAgent

Use a LuckyAgent build that includes the plugin module:

```bash
lh plugin validate /path/to/luckyagent-plugins/examples/starter
lh plugin install /path/to/luckyagent-plugins/examples/starter
lh plugin list
lh plugin show starter
```

Restart an existing `lh serve` or gateway process after installation changes.
In a chat, `/starter:review some-file.go` expands the packaged prompt and runs
the normal Agent Loop. `skill_read` exposes `starter:review`; `plugin_info`
lists available command and agent preset IDs. The `plugin_agent` tool runs
`starter:reviewer` in a separate child session with inherited execution policy.

```bash
lh plugin search review --marketplace /path/to/luckyagent-plugins/marketplace.json
lh plugin install starter --marketplace /path/to/luckyagent-plugins/marketplace.json
lh plugin install https://github.com/team/plugins.git --ref v1.0.0 --subdir plugins/example --trust
lh plugin disable starter
lh plugin enable starter
lh plugin update starter
lh plugin remove starter
```

`--trust` is required to activate MCP/hooks and allow skill script execution.
An update does not inherit execution trust for the previous content. Without
trust, executable bundles are installed disabled; instruction-only bundles can
be enabled with their scripts withheld. Installer state is under
`${runtimeHome}/plugins`, separate from loose `${runtimeHome}/skills`.
Uninstall removes the registration and retains cached snapshots so running
instances keep their files until restart.

## Bundle layout

```text
my-plugin/
  .lucky-plugin/plugin.json
  skills/review/SKILL.md
  commands/review.md
  agents/reviewer.md
  .mcp.json                 # optional
  hooks/hooks.json          # optional; Lucky protocol
  scripts/                 # optional
```

Minimum manifest:

```json
{"name":"my-plugin","version":"1.0.0","description":"Review code"}
```

`plugin.json` at the root, `.codex-plugin/plugin.json` and
`.claude-plugin/plugin.json` are supported entry points for the documented
subset. This is not a claim of complete Codex/Claude Code compatibility.
Unsupported executable fields in manifests, MCP declarations and hook definitions
fail package validation. Command/agent prompt execution-policy metadata is checked
by the LuckyAgent host at startup; `Read` and `lh plugin validate` only validate
packaging and preserve prompt contents, without enforcing that host policy.
See [format](docs/format.md), [installation](docs/install.md),
[CLI](docs/cli.md) and [capability boundaries](docs/architecture.md).

## Embed in another runtime

```go
manager, err := plugins.NewManager(filepath.Join(runtimeHome, "plugins"))
if err != nil { return err }
installed, err := manager.List()
if err != nil { return err }
for _, item := range installed {
    if item.Entry.Enabled && item.Error == "" {
        // Your host maps item.Bundle into its skill, MCP and hook runtimes.
        // Preserve trust and approval boundaries; never execute on inspection.
    }
}
```

The module does not import LuckyAgent, tools, API, gateway or orchestrator.
There is no dependency on a model provider or a running network service.

## Validate

```bash
GOWORK=off go build ./...
GOWORK=off go test -race ./...
GOWORK=off go vet ./...
```

`docs/ci-workflow.yml` is a GitHub Actions template (Linux, macOS and Windows).
Copy it to `.github/workflows/ci.yml` using a token with workflow permission to
enable hosted CI. The initial publishing credential does not have that scope;
only local Linux validation is reported for this release.

Git cloning is optional and needs an installed `git` executable. The installer
copies at most 64 MiB / 10,000 files, rejects symlinks/special files and records
source revision and SHA-256 digest. Those copy limits do not bound Git's network
download size. Trust is operator authorization, not an OS sandbox or signature.

Format references: [OpenAI plugin packaging](https://developers.openai.com/plugins/build/plugins)
and [Claude Code plugin manifests](https://code.claude.com/docs/en/plugins-reference).
