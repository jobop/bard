# Bard 开发与验证约定

本文件适用于整个仓库。代码注释使用英文。请在仓库根目录运行以下命令。环境准备、完整参数和验收条件见 [测试与复现](docs/testing.md)，自动执行的命令以 [CI 工作流](.github/workflows/ci.yml) 为准。

## 每次修改后

1. 查看 `git status --short` 和 `git diff`，检查新增文件，保留与本次任务无关的改动。提交前运行 `git diff --check` 和 `git diff --cached --check`，检查暂存内容中有无密钥、日志、缓存或无关生成物。
2. 行为有变化时，增加或更新可重复的回归用例。修复缺陷时，先复现，再用同一用例验证修复。检查成功路径、错误路径和被影响的隔离边界。
3. 修改代码、配置、插件、Skill 或可执行脚本后，运行 `bash scripts/regression-test.sh`。首次运行先执行 `npm ci --prefix plugins`。该套件包含 `go vet ./...`、两轮乱序竞态测试、插件打包、故障恢复、11 种拓扑及跨 Trace 隔离。修改过的 Go 文件还需通过 `gofmt -l` 检查，输出应为空。
4. 仅修改文档时，核对命令、参数、默认值、示例和相对链接。涉及双语文档时同步核对两种语言。更新 HTML 或 PDF 后，打开修改页检查排版、表格和链接。涉及启动命令的文档要用当前代码实际验证命令。
5. 修复测试发现的问题后重跑受影响的检查。报告实际执行的命令和结果，列出未跑项目及原因。需要推送时，核对远端提交和该提交的 GitHub Actions 全部作业结果，包括三种系统的原生测试。失败时定位原因、修复并复验，不能用旧提交的绿灯代替本次结果。

## 按改动追加验证

下表中的 MySQL、存储和规模测试可在对应的 CI 作业中完成。单机运行时，使用固定端口的套件串行执行。使用临时数据库和本地模拟存储，常规验证无需生产凭据或真实模型。

| 改动范围 | 验证入口 | 重点检查 |
| --- | --- | --- |
| 平台、文件、锁、本地通信或启动流程 | 运行下方原生测试，并检查三种系统的 CI | 在对应系统上实际启动进程，核对注册、下载内容和强杀重启后的缓存命中。交叉编译不能代替运行 |
| Namespace、身份、发现、缓存或访问策略 | `go test -race -shuffle=on -count=20 -run '^TestNamespace' ./...`，加上 `mysql-outage` 和 `storage` | 省略时使用 `default`。不同空间复用节点、Session、Trace 和 Span ID，检查拓扑、Span Link、按 ID 读取、缓存及归档均不串数据 |
| 调用链、回执、上游召回或 Harness | 常规回归中的 `bash samples/run.sh`、`bash samples/run.sh --isolation`、`bash samples/trusted.sh --hitl` | 并发分支互不可见，串行回执可追溯，重入按调用区分，跨 Trace 需要显式关联 |
| Server、租约、复制或持久化 | `mysql-outage`、`mysql-compact`、`mysql-sdk-direct`、`registration-chaos`，本地命令见 [测试矩阵](docs/testing.md) | 断库、只读、恢复补写、两个副本收敛、并发随机强杀后逐条核对已确认写入 |
| 拓扑同步、索引、内存或性能 | `scale`，服务端请求路径另跑 `WORKERS=8 NODES=64 DURATION=2s bash scripts/server-load.sh` | 62,000 份会话的增量同步与重启、1,000 份会话的进程故障恢复。记录错误数、吞吐和延迟 |
| S3、HTTP 归档、上传、下载或外部存储 | 按测试文档准备独立 Python 环境后运行 `python scripts/s3-test.py` | 核对自动归档、冷启动、字节一致性、错误摘要拒绝和共享桶隔离 |
| 真实模型工作流或验收断言 | `node --test samples/consumer.test.mjs`、`python3 -B scripts/live_e2e_test.py`、`actionlint .github/workflows/live-e2e.yml` | [手动工作流](.github/workflows/live-e2e.yml) 默认关闭付费请求。只有明确授权时才能启用 `live`，离线验证不可写成真实模型成功 |
| 开发小队样例 | `python -B -m unittest discover -s samples/dev-squad -v` | 离线单测与真实模型实验分开报告。仅在任务需要且已获授权时运行付费模型或沙箱 |

## 原生测试

在仓库根目录执行 `go vet ./...`、`go test -count=1 -timeout=8m ./...`、`go build -o bard ./cmd/bard`、`python3 scripts/platform-test.py ./bard` 和 `python3 -B -X utf8 scripts/sdk-direct-test.py ./bard`。直连用例需要 Python 3.9+ 和 Node.js 22.13+。Windows 使用 `bard.exe` 和 `python`。使用当前用户的私有临时目录，保持 socket 路径简短。CI 的 Ubuntu、macOS 和 Windows 作业独立执行，七组专项测试在 Linux 上执行。
