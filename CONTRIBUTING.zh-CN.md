## 参与贡献

每次 push 都会触发 [CI](https://github.com/jobop/bard/actions/workflows/ci.yml)，自动检查双副本切换、MySQL 中断、并发注册期间的进程强杀、归档恢复和拓扑隔离。无需模型密钥。

报告发现问题时，请附上 Harness 版本、最小复现步骤和预期的上游集合。用合成记录复现，避免公开凭证或私人会话。按改动范围在仓库根目录运行相关检查。

```sh
go vet ./...
go test -race ./...
(cd plugins && npm ci && npm test && npm run test:package)
bash samples/run.sh serial swarm
```

安装插件依赖后，运行 `bash scripts/regression-test.sh` 可串行验证并发配额、因果顺序、崩溃恢复和 11 种协作拓扑。测试使用本地进程与合成事件，无需模型服务。具备 [MySQL 测试环境](docs/04-cluster.md) 时，加上 `--mysql` 可分别验证默认模式和开启删除标记清理的模式。

[测试与复现](docs/testing.md)列出了跨 Trace 隔离、真实模型任务、容灾、混沌和压测入口。

论文的[中文全文](book/zh/README.md)和[英文全文](book/en/README.md)各自维护在一个 Markdown 文件中，修改时请同步两个版本。[GitBook Git Sync 配置](.gitbook.yaml)指向 `book/`，连接时选择 `main` 分支。[PDF 和 HTML](docs/editions) 按版本保存。

### 发布版本

在要发布的提交上创建并推送新标签，例如 `v1.2.3`。[发布流水线](.github/workflows/release.yml) 通过 Go 和插件测试后，会自动发布六个包含 server.yaml、插件和 Skill 的 Linux、macOS、Windows 压缩包、SHA-256 校验文件及更新说明。`v1.2.3-rc.1` 这类标签会创建预发布版本，保留当前稳定版的 Latest 标记。

同一标签还会触发 [SDK 发布](sdk/RELEASING.md)。例如，`v1.2.3` 会发布 `@jobop/bard-sdk@1.2.3` 和 `bard-session-sdk==1.2.3`。两个平台分别跳过已发布的版本。

在 Linux 上运行 `bash scripts/release.sh v1.2.3 dist` 可以只做本地打包。输出目录应为空。
