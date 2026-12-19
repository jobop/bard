# Bard plugins · 插件与 Skill

[English guide](../README.md#quick-start) · [中文快速开始](../README.zh-CN.md#快速开始)

For the native Daemon, run `bard daemon` and accept the prompt, or install explicitly with the Bard binary. No npm installation step is needed. Restart the Harness afterwards.

使用原生 Daemon 时，启动 `bard daemon` 按提示安装，或选择下方一条命令。插件和 Skill 已内嵌，安装后重启 Harness。

```sh
bard install pi
bard install opencode
bard install dsh
bard install dsh --profile tui
```

The default dsh profile is `headless`. For SDK-managed plugins use the [SDK installer](../sdk/typescript/README.md#install-a-direct-plugin) instead. Choose one integration per Harness.

dsh 默认使用 `headless`。应用自行管理会话时可选择 [SDK 插件](../sdk/README.zh-CN.md#插件)。同一个 Harness 只安装一种，避免重复上报。原有 npm 安装请先按下文手动移除，再切换到 CLI 管理。

| Harness | Default root · 默认目录 | Plugin · 插件 | Skill |
| --- | --- | --- | --- |
| Pi | `~/.pi/agent` | `extensions/bard.js` | `skills/bard/SKILL.md` |
| OpenCode | `~/.config/opencode` | `plugins/bard.js` | `skills/bard/SKILL.md` |
| dsh | `~/.dsh` | `profiles/<profile>/node_modules/bard-otel/` | `skills/bard/SKILL.md` |

The installer respects `PI_CODING_AGENT_DIR`, `XDG_CONFIG_HOME` and `DSH_HOME`. It skips identical files and stops on conflicts. For dsh, it backs up an existing patch to `cordis.patch.yml.before-bard` before adding the plugin. If it cannot safely extend the YAML list, use the [manual configuration](../docs/05-otel.md#启用). Avoid loading the same plugin twice through a project override or Pi’s `-e` flag.

安装器遵循上面的环境变量。重复安装会跳过相同文件，遇到同名不同内容会停止。修改现有 dsh 配置前会生成 `cordis.patch.yml.before-bard` 备份。如果无法安全追加 YAML 列表，请使用[手动配置](../docs/05-otel.md#启用)。已安装用户级插件时，请避免通过项目插件或 Pi 的 `-e` 再加载一次。

## Shell results · Shell 回执

After a synchronous worker delivers its result, end the same shell response with `bard receipt`. The plugin checks the dispatch identifier and ignores launch acknowledgments. A background launcher must never emit this marker on submission. Async integrations call SDK `receive` when the parent consumes the result. Native subagent integrations use their delivery hooks.

同步派工脚本拿到最终结果后，在同一次 Shell 返回的末尾执行 `bard receipt`。后台任务提交时不要执行。原生子 Agent 沿用原有交付事件。详见[传播和回执](../docs/05-otel.md#shell-结果交付)。

## Removal · 卸载

Use `bard uninstall pi`, `bard uninstall opencode` or `bard uninstall dsh` for CLI installations. The dsh command covers all managed profiles.

CLI 安装使用 `bard uninstall <Harness>`。dsh 会移除所有由 CLI 管理的 profile 中的 Bard 插件并恢复备份。

For external installations, remove the files installed for the target harness using the paths printed by the installer. For dsh, remove the `bard-otel` insert entry from the selected profile’s `cordis.patch.yml`. Keep the shared dsh skill if another profile still uses it. Restart the harness.

外部安装请根据安装时输出的路径移除插件与 Skill。dsh 还需从相应 profile 的 `cordis.patch.yml` 移除 `bard-otel` 插入项。其他 profile 仍在使用时请保留共享的 Skill。最后重启 Harness。

## Rebuild and verify · 重新打包与验证

Run from the repository root. The test uses an isolated home and an offline npm cache. The archive includes third-party licenses in `THIRD_PARTY.txt`.

在仓库根目录执行。安装测试使用隔离的用户目录与离线 npm 缓存。第三方依赖许可证随包附在 `THIRD_PARTY.txt` 中。

```sh
cd plugins
npm ci
npm test
npm run bundle
npm run test:package
```
