# Ownership and capability boundaries

## Repository boundary

`luckyagent-plugins` owns package data, not an Agent implementation. It uses
only the Go standard library. `Read` parses content without executing it;
`Manager` stages, validates and copies sources, pins digest/revision, and
atomically publishes the installation index. Git download is the only installer
subprocess. No lifecycle install/uninstall scripts run.

LuckyAgent maps verified enabled bundles at startup into its existing owners:

| Capability | Host owner | v0.1 behavior |
| --- | --- | --- |
| Skill instructions | Agent skill snapshots and `skill_read` | Namespaced `plugin:skill`; merged with loose skills |
| Skill scripts | Plugin tool adapter | Trusted only, normal approval, bounded process execution; blocked in iso mode |
| Command prompts | Agent input boundary | `/plugin:command`, literal `$ARGUMENTS`; normal chat execution |
| Agent instruction presets | Host sessions and Agent Loop | Separate child session, inherited model/scope/policy; no recursive delegation |
| MCP | Host MCP manager | Namespaced stdio/Streamable HTTP servers, normal MCP tool approvals/lifecycle |
| Tool hooks | Host hook runner | Native Lucky PreToolUse/PostToolUse, merged with user hooks |
| Package lifecycle | Plugin manager and `lh plugin` | Local/Git install, inspect, update, enable, disable, remove |
| Marketplace | Plugin catalog and CLI | Explicit local/HTTPS catalogs, search and exact-name install |

Installed state is deliberately separate from `config.json`; there are no new
configuration keys. The installation index has independent schema version 1.
An enabled plugin's hooks are explicit operator-authorized policy: they run
even when the user's separate `hooks.enabled` flag is false. Disabled user hooks
remain disabled. If plugin hooks are present, the merged runner fails closed.
The current host's hook runner uses its own timeout and does not stop immediately
when a chat is canceled. Rewritten tool arguments are checked against the turn
policy again before execution.

The host executes skill scripts on supported Unix platforms in a separate
process group, cleaning up ordinary descendants on cancellation and completion.
Windows script execution is currently rejected because process-tree cancellation
has not been implemented there. Management and instruction-only plugins remain
available. Execution trust is not an OS sandbox; a trusted executable must not
be treated as safely confined by these lifecycle controls.

Every runtime uses an immutable startup snapshot. Changes through another
`lh plugin` process require runtime restart. Uninstall retains cached files;
the manager does not delete files still referenced by active runtimes. There
is no filesystem watcher that silently activates changed source contents.

## Compatibility scope

OpenAI and Claude Code provide packaging conventions for skills and MCP, with
other runtime-specific surfaces. The parser accepts the documented manifest
locations, selected resource fields and common MCP declarations. Native Lucky
hooks use the host's existing Payload/Decision protocol. Foreign hook protocols
are rejected even when their event names are the same. Prompt execution-policy
overrides that the host cannot enforce are also rejected at runtime startup.

The following are not implemented and must not be presented as supported:

- Full Claude/Codex event and hook protocol parity; start/stop/session/compact hooks.
- App connector OAuth installation, LSP servers, output styles and MCP auth discovery.
- Foreign agent `model`, tool allowlists, permission modes or execution overrides.
- Automatic dependency resolution, signed packages or a managed public registry.
- ZIP distribution, automatic background updates, runtime hot unload or snapshot GC.
- A plugin management UI in Android/web or per-project installation scope.

Before promoting these features, add end-to-end host tests for execution,
permissions, cancellation, scope isolation and removal. Parsing a field is not
proof that its behavior has been implemented.

## Next milestones

1. Enforce agent-specific models/tool allowlists with inherited parent limits.
2. Introduce one typed lifecycle-event API and explicit foreign protocol adapters.
3. Add project scope and dependency/version conflict resolution.
4. Add signed registry metadata and transactional runtime reconciliation.
5. Expose management API/UI and per-component health information.

Source baselines checked 2026-10-18:
[OpenAI packaging](https://developers.openai.com/plugins/build/plugins),
[Claude manifest reference](https://code.claude.com/docs/en/plugins-reference),
[Claude marketplaces](https://code.claude.com/docs/en/plugin-marketplaces).
