# 插件格式与兼容范围

`plugins.Read(root)` 读取、校验并返回 `Bundle`。它不运行脚本，不探测 CLI，不启动 MCP，也不联网。安装、信任判断和宿主执行是另外的步骤。

## 清单位置

按下列顺序选择第一个存在的清单：

1. `.lucky-plugin/plugin.json`
2. `plugin.json`
3. `.codex-plugin/plugin.json`
4. `.claude-plugin/plugin.json`

前两种返回 `Format: "lucky"`，后两种分别返回 `codex`、`claude`。优先清单损坏时直接报错，不回退到其他清单。

最小清单：

```json
{
  "name": "review-kit",
  "version": "1.0.0",
  "description": "Code review workflows"
}
```

`name`、`version` 必填。名称必须是 1–48 字符的小写 slug：小写字母、数字和分隔用的单个 `-`，不允许首尾 `-`、连续 `--`、下划线或路径分隔符。版本要求 `major.minor.patch`，支持 `-prerelease`、`+build`；不支持 `v` 前缀或数字标识的非法前导零。

`description` 为字符串。以下元数据允许存在，但不会产生执行行为：`author`、`authors`、`homepage`、`repository`、`license`、`keywords`、`category`、`displayName`、`interface`。

已实现的资源字段是 `skills`、`commands`、`agents`、`mcpServers`（或 `mcp_servers`）、`hooks`。其他非空字段会报错，包括 `lspServers`、`apps`、`oauth`、`entrypoint` 等。空的未实现字段会被忽略。JSON 对象不允许重复键。

## Skill、命令和 Agent 指令

省略字段时，分别递归发现 `skills/`、`commands/`、`agents/`；默认目录不存在是正常情况。显式路径必须存在。

```json
{
  "name": "review-kit",
  "version": "1.0.0",
  "skills": ["skills", "extra-skills/security/SKILL.md"],
  "commands": "commands",
  "agents": ["agents/reviewer.md"]
}
```

每个字段接受一个相对路径或相对路径数组；空数组关闭该资源的默认发现。路径可指向目录或单个相应文件：

- Skill 只收集文件名严格为 `SKILL.md` 的文件，名称取其父目录名。
- Commands 和 agents 只收集 `.md` 文件（扩展名不区分大小写）。名称取当前资源目录下的相对路径，去掉扩展名；例如 `commands/db/check.md` 的名称为 `db/check`。
- 直接指定命令或 Agent 文件时，名称取文件名去掉扩展名。
- 同类资源不允许同名；同一绝对文件被重复引用时只收集一次。返回结果按名称排序。

每个 `Prompt` 包含 `Name`、绝对 `Path` 和原始 `Content`。`Read` 不给名称加插件前缀，不执行 YAML frontmatter，不把 Agent 文件注册成运行中的 Agent。命名空间和执行方式由宿主确定。

`PromptBody` 会去掉文件开头完整的 YAML frontmatter。`ExpandCommand` 仅作文本宏展开：将 `$ARGUMENTS` 替换为原始参数；模板没有该标记且参数非空时，将参数追加到 `User arguments:` 段落。它不执行 shell 插值、反引号或 `!` 命令。

LuckyAgent 宿主当前将命令和 Agent 文件作为继承宿主模型的指令预设，不实现外部格式的 `model`、`tools`、`allowed-tools`、`permissionMode` 等执行策略。宿主拒绝这些策略字段，避免把它们当成已经生效的权限限制。

## MCP

`mcpServers` 和 `mcp_servers` 是别名，不能同时指定。它们接受服务器对象或相对 JSON 文件路径。字段省略时依次发现 `.mcp.json`、`mcp.json`；只使用第一个存在的文件。

```json
{
  "mcpServers": {
    "local": {
      "type": "stdio",
      "command": "node",
      "args": ["${LUCKY_PLUGIN_ROOT}/server.js"],
      "env": {"DATA_DIR": "${LUCKY_PLUGIN_ROOT}/data"},
      "timeout_seconds": 30
    },
    "remote": {
      "type": "http",
      "url": "https://example.com/mcp",
      "credential_ref": "review-service"
    }
  }
}
```

此片段展示清单中的 MCP 字段；完整清单还需 `name` 和 `version`。独立配置文件既可直接写服务器对象，也可包一层 `{"mcpServers": {...}}` 或 `{"mcp_servers": {...}}`；包装层不接受其他字段。

服务器名称需满足 `[A-Za-z0-9][A-Za-z0-9_.-]{0,63}`。支持字段如下：

| 字段 | 类型与含义 |
| --- | --- |
| `transport` / `type` | `stdio` 或 `http`；二者不能同时存在。省略时有 URL 为 HTTP，否则为 stdio |
| `url` | HTTP(S) URL，不允许 userinfo 或 fragment |
| `command` | stdio 可执行程序名或路径，不经过 shell 解析 |
| `args` | 字符串数组，不经过 shell 拆词 |
| `env` | 字符串到字符串的映射；变量名不能包含 `=` 或 NUL |
| `cwd` | 插件目录内的现有目录；stdio 省略时为插件根目录 |
| `credential_ref` / `credentialRef` | 宿主凭据引用；仅 HTTP 可用，不能同时指定两个别名 |
| `timeout_seconds` / `timeoutSeconds` | 0–3600 的整数；不能同时指定两个别名 |
| `disabled` | 布尔值 |

stdio 必须提供 `command`，不能同时提供 `url`。HTTP 不能带 `command`、`args`、`env` 或 `cwd`。含分隔符的相对 executable 路径按插件根目录解析；绝对系统 executable 路径允许使用。参数是传给进程的数据，不会被当成资源路径逐项解释。

未实现 SSE、OAuth、自定义 headers、明文 API key、输入交互或其他 MCP 字段；出现这些字段即报错，包括空 `headers`。这不是对所有 Codex/Claude MCP 扩展字段的完整兼容。

## 原生 Lucky Hooks

仅 Lucky 格式接受 hooks。`hooks` 可以是相对 JSON 文件路径或内联对象；省略时发现 `hooks/hooks.json`。文件可直接包含事件，也可包一层 `{"hooks": {...}}`。

```json
{
  "pre_tool_use": [
    {"match": ["terminal"], "sources": ["cli"], "script": "scripts/check.py"}
  ],
  "post_tool_use": [
    {"match": ["file_read"], "command": "python \"${LUCKY_PLUGIN_ROOT}/scripts/redact.py\""}
  ]
}
```

仅支持 `pre_tool_use`、`post_tool_use`，事件值必须是数组。每条 hook 只接受 `match`、`sources`、`command`、`script`，且必须提供且仅提供一种 `command` 或 `script`。

`script` 必须是插件目录内现有普通文件，读取后成为绝对路径。`command` 是由宿主 shell 执行的命令字符串。读取阶段不执行它们。对于跨平台插件，优先使用 `script`，避免依赖 shell 引号和解释器差异。

LuckyAgent 宿主把 JSON Payload 写到 hook stdin：

```json
{"event":"PreToolUse","tool":"terminal","arguments":"{\"command\":\"pwd\"}","source":"cli","session_id":"..."}
```

PostToolUse 还会提供 `output`、`error`。stdout 使用 Lucky Decision 格式，例如：

```json
{"decision":"block","reason":"This operation is blocked"}
```

`decision` 可为 `allow`、`block`、`modify`；修改参数用字符串字段 `modified_arguments`，修改输出用字符串字段 `modified_output`。具体匹配、超时和执行由宿主的 hook runner 实现。

Claude/Codex hooks 的 stdin/stdout 协议不同，不能只转换事件名就执行。兼容清单包含非空 hooks 时会明确报错；原生清单里的 `PreToolUse`、`PostToolUse` 等外部事件名也会报错。需要同时改为 Lucky 清单、snake_case 事件和 Lucky Payload/Decision 协议。其他生命周期事件、prompt hooks、agent hooks、异步 hooks 均未实现。

## 路径与根目录变量

资源路径必须相对插件根目录。绝对资源路径、任意 `..` 路径段、Windows 盘符、UNC、symlink 和非普通资源文件均被拒绝；资源目录遍历不跟随 symlink。根目录及被访问路径的组件也不能是 symlink。

以下变量在 MCP 运行字段、hook script 和 hook command 中替换为插件绝对根目录：

- `${LUCKY_PLUGIN_ROOT}`
- `${CODEX_PLUGIN_ROOT}`
- `${CLAUDE_PLUGIN_ROOT}`

MCP 的 executable/args/env/URL 进行字面量替换。`cwd` 和 hook `script` 仍须位于插件内，不接受 `..`。hook `command` 的替换按 POSIX shell 当前引号上下文处理：无引号处引用根路径片段，双引号内转义 shell 特殊字符，单引号内处理 apostrophe。清单资源引用本身仍应使用相对路径。

这些检查限定插件文件的读取边界，不构成执行脚本的系统沙箱。宿主必须另行落实安装摘要、信任、每次调用审批、取消/超时、工具边界和子 Agent 权限继承。
