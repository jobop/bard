# Bard plugins · 插件与 Skill

[English guide](../README.md#quick-start) · [中文快速开始](../README.zh-CN.md#快速开始) · [Download the npm package](https://github.com/jobop/bard/raw/refs/heads/main/plugins/bard-otel-0.1.0.tgz)

The repository ships a prebuilt npm tarball for Pi, OpenCode and DeepSeek Harness. It includes the Bard skill and the plugin dependencies. Use Node.js 22+ and npm. From the repository root, run one command for each harness you use.

仓库中的 npm 包包含三个预构建插件、依赖和 Bard Skill，无需构建源码。从仓库根目录按需执行，每个 Harness 安装一次。

```sh
npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" pi
npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" opencode
npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" dsh
```

To use a different dsh profile, append its name, for example `dsh tui`. Start the daemon before restarting the harness. The installer leaves model settings and credentials alone.

dsh 默认接入 `headless`，也可以在命令末尾指定其他 profile，例如 `dsh tui`。先启动 Daemon，再重启 Harness。模型与账号由各 Harness 管理。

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

Remove the files installed for the target harness using the paths printed by the installer. For dsh, remove the `bard-otel` insert entry from the selected profile’s `cordis.patch.yml`. Keep the shared dsh skill if another profile still uses it. Restart the harness.

根据安装时输出的路径移除插件与 Skill。dsh 还需从相应 profile 的 `cordis.patch.yml` 移除 `bard-otel` 插入项。其他 profile 仍在使用时请保留共享的 Skill。最后重启 Harness。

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
