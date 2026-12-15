# Adding a Harness adapter · 接入新 Harness

Bard compiles trusted adapters into its executable. Registration happens at build time and process initialization. A running daemon never downloads or loads third-party Go libraries. Deploy a compatible build to the directory and archive services as well as the participating daemons before using a new harness name.

Bard 在构建时打包适配器，启动时完成注册。用户仍然安装一个二进制。新增 Harness 后需要重新构建，并在启用新名称前升级参与协作的 Server、Archive 和 Daemon。运行中的 Daemon 不加载任意第三方 Go 代码。

## Files · 文件

| File | Responsibility | 职责 |
| --- | --- | --- |
| [NAME.json](pi.json) | One manifest for the Go installer, CLI and npm build | 程序名、配置目录、会话位置、共享参数、插件和 Skill 的安装路径 |
| [NAME.go](pi.go) | Register an [Adapter](registry.go) during initialization | 识别和校验原生 ID、读取原生格式、提取可见文本，可自定义探测 |
| [plugins/NAME.js](../../plugins/pi.js) | Bind the harness lifecycle to the [OTel SDK](../../plugins/sdk.js) | 接入会话打开、派工、回执和退出刷新，保持调用上下文 |

Use the same lowercase ID in the filenames, manifest, Go registration and JS `setup` call. The build discovers manifest files automatically. No edits to the daemon dispatch loop or protocol allowlists are required for a new adapter using existing wire formats.

每项集成的文件名、清单、Go 注册和 JS 的 `setup` 使用同一小写标识。构建脚本自动发现清单。复用现有传输格式时，新增适配器无需修改 Daemon 主流程或协议白名单。

## Discovery and installation · 探测与安装

- `config` and `source` resolve independently. Each uses an absolute `env` override or a home-relative `base`, then appends `path`. See [OpenCode](opencode.json) for separate XDG locations.
- `executable` on PATH or an existing config directory triggers detection. Supply `Probe` to replace this rule. Only the standalone daemon uses default sources. Network publication requires an explicit flag or source policy.
- `plugin` and `skill` are relative to the config root. The optional profile patch and package manifest support the [dsh integration](dsh.json). The daemon owns conflict detection, backups and uninstall.

`config` 和 `source` 分别解析，优先采用环境变量指定的绝对路径，否则用用户目录下的 `base`，最后拼接 `path`。默认探测 PATH 中的程序或已有配置目录，可用 `Probe` 覆盖。自动探测不会授权网络共享。插件和 Skill 路径相对配置目录，安装冲突、备份与卸载由公共安装器负责。

## Reading sessions · 读取会话

Directory adapters implement `Match` and `Verify`. Match only candidate filenames and check the native ID again on the exact bytes being published. Database adapters supply `ReadDatabase` and may watch a `Sidecar` such as a WAL file. Use `Parse` for visible text and `Native` for explicit native exports. Add tests for malformed records, ambiguous IDs and hidden content.

目录型适配器使用 `Match` 匹配候选文件，使用 `Verify` 从实际读取的内容再次确认 ID。数据库型适配器使用 `ReadDatabase` 只读查询指定会话，可通过 `Sidecar` 观察 WAL。默认由 `Parse` 提取可见文本，显式开启原生导出后才使用 `Native`。请覆盖损坏记录、歧义 ID 和敏感字段等测试。

## Build and test · 构建与验证

Run from the repository root. Commit the regenerated plugin bundle with the adapter. The final command creates a temporary fourth harness and tests discovery, installation, OTLP event handling, filtered retrieval and removal without a model.

在仓库根目录执行以下命令，并将重新生成的插件包与适配器一同提交。最后一项测试在临时目录添加第四种 Harness，验证从安装到回读和卸载的完整流程，无需模型。

```sh
(cd plugins && npm ci && npm run bundle && npm test && npm run test:package)
go test -race ./...
bash scripts/adapter-test.sh
```
