# LuckyAgent 插件命令

这些命令由 LuckyAgent 宿主提供，独立模块只负责解析和安装。插件保存在 `config.NewManager().HomeDir()/plugins`，默认是 `~/.luckyagent/plugins`。

管理命令不会构造 Agent、连接 MCP、执行插件脚本或 hooks。安装、更新、启用、禁用、删除只保存本地状态；已运行的 LuckyAgent 不会在这些命令中热加载，重启运行实例后生效。

| 命令 | 用途 |
| --- | --- |
| `lh plugin list` | 列出已安装插件的版本、启用和信任状态；损坏的插件会列出错误 |
| `lh plugin show <name>` | 查看已安装插件的来源、ref、revision、digest 和贡献内容数量 |
| `lh plugin validate <path>` | 只读校验本地插件目录；不安装，不读取运行时配置 |
| `lh plugin search [query] --marketplace <source>` | 搜索本地或 HTTPS marketplace 索引；必须指定索引来源 |
| `lh plugin install <source>` | 从本地目录或 HTTPS Git 仓库安装插件 |
| `lh plugin install <name> --marketplace <source>` | 从索引中按插件名称精确安装；不接受模糊名称 |
| `lh plugin update <name>` | 从已记录来源重新安装，并保留原名称；新版本不会继承旧版本的执行信任 |
| `lh plugin enable <name>` | 启用插件；包含 MCP/hooks 的插件必须先对当前安装版本授信 |
| `lh plugin disable <name>` | 禁用插件 |
| `lh plugin remove <name>` | 删除安装登记，保留缓存快照供已运行实例继续使用 |

所有命令都支持 `--json`。`list` 和 `search` 返回数组，`show` 返回安装记录及解析后的 bundle，`validate` 返回解析后的 bundle。修改命令返回 `action`、`name`、`plugin` 或 `enabled`、`runtime_restart_required` 和 `message`。

## 安装、Git 选项和信任

```bash
lh plugin validate ./my-plugin
lh plugin install ./my-plugin
lh plugin install https://github.com/example/plugins.git --ref v1.0.0 --subdir plugins/reviewer
lh plugin show reviewer --json
```

`install` 和 `update` 支持：

| 参数 | 作用 |
| --- | --- |
| `--trust` | 显式信任本次安装快照中的可执行能力。安装命令本身仍不执行代码 |
| `--ref <ref>` | 选择 Git 分支、标签或 commit；本地目录不接受此参数 |
| `--subdir <path>` | 选择来源目录内的插件子目录，不能跳出来源根目录 |

仅含提示词的插件可以在未授信时启用；包含 MCP/hooks 的插件未传 `--trust` 时安装为禁用。未授信的 skill 脚本不会被注册为可执行工具。

更新默认沿用安装记录中的来源、ref 和 subdir，传入非空 `--ref` 或 `--subdir` 可覆盖。更新不会沿用旧版本的 `trusted` 值：需要执行新版本时，必须再次传 `--trust`。更新保持此前手动禁用的状态，之后仍需 `enable`。

```bash
lh plugin update reviewer --ref v2.0.0 --trust
lh plugin enable reviewer
# 重启正在运行的 LuckyAgent，让新版本生效。
```

## Marketplace

`--marketplace` 接受本地 `marketplace.json` 路径或 HTTPS URL。读取索引不会安装插件或执行代码；只有 `install` 才下载并保存所选插件。

```json
{
  "name": "team-plugins",
  "plugins": [
    {
      "name": "reviewer",
      "description": "Review instructions",
      "source": "./plugins/reviewer"
    }
  ]
}
```

本地索引的相对来源按索引文件所在目录解析，不能跳出该目录。HTTPS 索引只能引用 HTTPS Git 仓库。

```bash
lh plugin search review --marketplace ./marketplace.json --json
lh plugin install reviewer --marketplace ./marketplace.json
lh plugin install reviewer --marketplace https://example.com/marketplace.json --ref v2.0.0 --trust
```

安装时 `--ref`、`--subdir` 优先于 marketplace 条目中的对应值。执行信任始终由本次命令的 `--trust` 决定，索引不授予信任。
