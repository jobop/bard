## SDK 安装包

新版本会在 [GitHub Releases](https://github.com/jobop/bard/releases) 中列出安装命令、对应标签的文档和发布作业。SDK 接口变化、兼容性与迁移步骤记录在[版本与升级](CHANGELOG.md)。

推送新的 `vX.Y.Z` 标签时，[SDK 流水线](../.github/workflows/sdk.yml)会测试、打包、试装两个 SDK，分别检查 npm 和 PyPI，仅发布缺少的版本。普通分支推送只验证和打包。版本号写入临时构建目录，源文件中的开发版本不随发布修改。

| Git tag | npm | PyPI |
| --- | --- | --- |
| `v1.2.3` | `1.2.3`（latest） | `1.2.3` |
| `v1.2.4-rc.1` | `1.2.4-rc.1`（next） | `1.2.4rc1` |

预发布支持 `alpha.N`、`beta.N`、`rc.N`、`dev.N`。其他后缀无法保证两个平台的版本对应，SDK 打包会报错。先运行 `npm ci --prefix plugins`，再运行 `bash scripts/sdk-pack.sh dist v1.2.3` 可在本地试装，需 npm、pip、setuptools 和 wheel，输出目录应为空。补发时在 Actions 的 SDK 工作流选择原标签，指定 `npm`、`pypi` 或 `both`。默认 `none` 仅验证。

当 npm 上还没有 `@jobop/bard-sdk` 时，首发使用仓库密钥 `NPM_TOKEN`，不限版本。请在 npmjs.com 用有权创建该包的账号生成短期细粒度令牌，将 Packages and scopes 设为 Read and write，授权 `@jobop` 并勾选 Bypass 2FA。首发后在 npm 包设置中配置可信发布，再撤销令牌并删除密钥。后续 npm 和 PyPI 均使用 GitHub Actions 可信发布，设置仓库 `jobop/bard`、工作流 `sdk.yml`，环境名留空。npm 需允许直接执行 `npm publish`。已存在的版本会跳过，可信发布失败不会自动改用令牌。

npm 接受上传后，流水线会从公开仓库下载指定版本，用独立的空缓存与已验证的安装包逐字节比较。如果只看到 `0.0.0-stage` 占位版本，流水线会等待约五分钟。超时请先检查公开版本和账号的 Staged Packages，避免重复上传。

**补发旧标签的 npm 包**。如果原标签的工作流需要修复，在 `main` 运行新版 SDK 工作流，填写 `publish=npm` 和原 SDK 标签推送的运行 ID，例如下方的 `v0.1.1`。工作流核对仓库、标签提交和打包作业结果，复用仍在保留期内的安装包，不重打标签，不发布 PyPI。已发布的 npm 版本只验证公开下载，不重复上传。补发时不为旧产物生成指向 `main` 的构建证明。

```sh
gh workflow run sdk.yml -R jobop/bard --ref main -f publish=npm -f npm_run=50029769818
```

### Publishing and upgrades

New [GitHub Releases](https://github.com/jobop/bard/releases) include pinned install commands, documentation for the tag and a link to the registry jobs. See [SDK versions](CHANGELOG.md) for API changes and migration notes.

The [SDK workflow](../.github/workflows/sdk.yml) builds, tests and installs both packages on a new version tag. It publishes only versions missing from each registry. Branch pushes never publish. The build updates temporary copies of the manifests. For a local check, run `npm ci --prefix plugins` followed by `bash scripts/sdk-pack.sh dist v1.2.3` with npm, pip, setuptools, wheel and an empty output directory.

Tag `v1.2.3` publishes both SDKs as `1.2.3`. Tag `v1.2.4-rc.1` publishes npm `1.2.4-rc.1` under `next` and PyPI `1.2.4rc1`. Supported prerelease suffixes are `alpha.N`, `beta.N`, `rc.N` and `dev.N`. Other suffixes fail SDK packaging. For a retry, dispatch the SDK workflow on the original tag with `npm`, `pypi` or `both`. The default `none` verifies only.

If `@jobop/bard-sdk` does not yet exist on npm, the workflow uses the repository secret `NPM_TOKEN` for the first publication at any version. On npmjs.com create a short-lived granular token with permission to create the package under `@jobop`, read and write access to that scope and Bypass 2FA enabled. After the first publication configure trusted publishing on the package, then revoke the token and delete the secret. Use GitHub Actions trusted publishing for both registries with `jobop/bard`, workflow `sdk.yml`, no environment and direct `npm publish` permission on npm. Published versions are skipped. A trusted publishing failure never falls back to the token.

After uploading, the workflow uses an empty cache to download the exact public npm version and compares its bytes with the verified package. If only the `0.0.0-stage` placeholder is visible, it waits about five minutes. On timeout check the public version and your Staged Packages before retrying.

To retry a tag whose workflow needs a fix, run SDK on `main` with `publish=npm` and `npm_run` set to the original SDK tag push run ID. See the [v0.1.1 command](#sdk-安装包). The workflow checks the repository, tag commit and verification job before reusing the unexpired package. If the version is already public, the retry verifies the download without uploading again. It leaves the tag and PyPI unchanged and omits provenance that would identify the retry on `main` as the build.
