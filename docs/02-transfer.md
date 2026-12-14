# 2 · Session 上报与拉取 v1

归档服务是独立的数据服务。第三方实现只需遵守下面的 HTTPS 接口，内部存储可替换。TLS 1.3 双向认证，服务端证书为 archive.TOPIC.bard，发布与读取方为 NODE.TOPIC.bard。archive 为保留节点名。每个服务实例绑定一个 Topic。Daemon 只访问本机配置允许的归档地址，禁止重定向。

## POST /v1/snapshots

上传者必须是 Session 的所有者。JSON 请求上限 96 MiB。以下用占位符表示哈希。

```json
{"session":"alice/fix","meta":{"provider":"dsh","count":1,"version":"<64 hex>","readers":["bob"],"readable":false},
 "records":[{"role":"assistant","text":"Check staging config","index":0,"offset":0}]}
```

- records 是解析后的可见文本段。role 取 user 或 assistant。index 为文本块序号，offset 为块内 Unicode 码点偏移，从 0 开始，每段最多 4096 码点。count 为记录段数。readable 是目录派生字段，鉴权只使用证书身份与 readers。
- version 为 records 的 SHA-256 小写十六进制。使用 Go encoding/json.Marshal([]api.Record) 的紧凑 UTF-8 字节，字段顺序 role、text、index、offset，默认 HTML 转义，无尾换行。服务端复算。读者列表独立于版本。
- 成功返回 HTTP 200 和 JSON 字符串形式的版本。按 Topic 与 Session 整体替换，重复上传相同快照可重试。只保留最近一次写入，没有并发写入仲裁。上报成功后另行登记 [拓扑](01-topology.md)。两步不保证事务性，登记失败时重新执行 upload。

## POST /v1/read

直连 Daemon 使用 /read，分页字段相同。start 缺省为 0，size 必填，取 1–16。仅信任证书身份，读取前检查所属 Topic 和 readers。

```json
{"op":"read","session":"alice/fix","version":"<64 hex>","start":0,"size":1}
```

```json
{"session":"alice/fix","version":"<64 hex>","records":[{"role":"assistant","text":"Check staging config","index":0,"offset":0}],"next":null}
```

next 为下一段位置，null 表示结束。客户端须核对 session 与 version。归档接口的失败响应为文本，400 表示格式、摘要或分页错误，403 表示拒绝，404 表示不存在，409 表示版本已变化，502 表示存储错误。遇到版本变化应重新获取目录，不要拼接不同版本的分页。

## 参考实现

从仓库根目录执行 `go build -o bard ./cmd/bard` 和 `sh scripts/demo.sh` 后进入 .demo。目录已存在时在干净工作目录演示。分别运行以下进程。

```sh
../bard server server.json
../bard archive archive.json
../bard --socket alice.sock daemon alice.json
../bard --socket bob.sock daemon bob.json
```

在另一个终端的 .demo 下执行以下命令。演示环境同步周期为 2 秒，确认 retrieval 已为 http 后可停止 Alice 再读取。

```sh
version=$(../bard --socket alice.sock upload alice/fix | jq -er '.meta.version')
sleep 3
../bard --socket bob.sock topology
../bard --socket bob.sock read alice/fix --version "$version"
```

Server 配置 archives（Topic 到 host:port 的映射）和 catalog（可持久化的元数据文件路径），发布和消费节点配置 archive（对应 host:port）。示例见 [demo.sh](../scripts/demo.sh)。archive.json 中的 storage 可选以下两种。

```json
{"type":"memory"}
```

内存仅适合调试。服务重启丢失正文，目录条目可能仍存在，读取返回 404。没有自动淘汰。

```json
{"type":"s3","endpoint":"s3.us-east-1.amazonaws.com","region":"us-east-1","bucket":"my-private-bucket"}
```

预先创建私有桶。仅为 archive 进程设置 AWS_ACCESS_KEY_ID、AWS_SECRET_ACCESS_KEY 和可选的 AWS_SESSION_TOKEN。只需对应前缀的 GetObject、PutObject 权限。对象键为 bard/v1/TOPIC/NODE/ALIAS.json。默认 HTTPS，只有回环 IP 可配置 insecure=true。当前每次分页在服务内读取并验证完整对象，消费端只收到请求的页。大快照高频翻页会增加对象存储流量。
