# Tianyue Bastion Tunnel

用于**已获授权的内部堡垒机访问**场景：该守护进程接收浏览器当前登录会话的本机交接信息，向堡垒机申请连接参数，并把堡垒机 TLS/BhProto 隧道转换为本地 SSH 端口。

> **授权与边界**：仅在你拥有明确访问授权的堡垒机、目标资产和账户范围内使用。本项目会处理短期会话 token、`BHWSID` cookie 和解密后的连接参数；不要将这些值写入文档、终端截图、日志平台、issue 或版本库。

## 功能概览

- 浏览器 userscript 捕获当前 HTTPS 堡垒机页面的启动响应，并将 session 交给仅绑定回环地址的本机 API。
- 通过 `/client/protocol/getParam` 获取并解密本次会话的 tunnel 参数。
- 使用 TLS 1.2 与 BhProto 帧协议，将本地 TCP/SSH 流量转发到目标服务。
- portal 域名和 tunnel server 地址从当前浏览器页面与 `bhap` payload 动态获取，不依赖特定堡垒机 IP。
- 建立目标 SSH banner **之前**最多自动尝试 3 次；已建立 SSH 会话中断后不会进行不安全的透明重连。
- 提供 SSE 实时日志和无敏感信息的状态接口，便于 userscript 显示 session 刷新提示。

## 架构与数据流

```text
当前 HTTPS 堡垒机页面
        │ POST /client/protocol/get 的响应（bhap payload）
        ▼
client/bhap-extract.user.js
        │ POST http://127.0.0.1:61212/session
        │ { token, bhwsid, domain, server_addresses }
        ▼
bhtunneld（本机）
  ├─ GET <domain>/client/protocol/getParam?token=...
  ├─ 带 BHWSID cookie、解密 local 参数
  ├─ TLS 1.2 + BhProto 连接 tunnel_server
  └─ 监听本地 TCP 端口
        ▲
        │ ssh -p <listen-port> <account>@127.0.0.1
        │
本地 SSH 客户端
```

控制 API 默认监听所有网卡。它不包含认证机制，必须仅部署在可信私有网络中，并使用主机防火墙或安全组限制访问来源；若只在本机浏览器使用，显式绑定 `127.0.0.1`。SSH listener 同样可按需要只开放本机，也可以按需提供给内网其他设备。

## 目录结构

```text
cmd/bhtunneld/          可执行程序入口与命令行参数
internal/handoff/       浏览器 session 交接 API、SSE 日志、状态接口
internal/session/       getParam 请求、RC4 解密与 tunnel 端点解析
internal/tunnel/        TLS/BhProto 建立、重试、转发与 session 状态
internal/bhproto/       8 字节 BhProto 帧编解码
internal/logbus/        内存日志环形缓冲与订阅总线
```

配套浏览器脚本位于项目同级目录：`../client/bhap-extract.user.js`。

## 前置条件

- Go 1.26 或与 `go.mod` 相兼容的 Go 版本。
- 已获授权的堡垒机账户，以及可在浏览器中正常发起目标 SSH 会话的权限。
- 本机能够访问堡垒机 portal 与 payload 提供的 tunnel server。
- 浏览器安装 Tampermonkey 或兼容 userscript 管理器。
- SSH 客户端，例如 macOS/Linux 自带的 OpenSSH。

## 构建

在本目录运行：

```bash
go test ./...
go vet ./...
go build -o bhtunneld ./cmd/bhtunneld
```

也可以直接运行：

```bash
go run ./cmd/bhtunneld
```

## Releases 与跨平台二进制

GitHub Actions 会构建以下目标：

| 系统 | 架构 | Release 文件名 |
| --- | --- | --- |
| macOS | Intel (`amd64`) | `bhtunneld_<version>_darwin_amd64` |
| macOS | Apple Silicon (`arm64`) | `bhtunneld_<version>_darwin_arm64` |
| Linux | x86_64 (`amd64`) | `bhtunneld_<version>_linux_amd64` |
| Linux | ARM64 (`arm64`) | `bhtunneld_<version>_linux_arm64` |

普通推送到 `main` 会执行测试、静态检查及四目标交叉编译；每次成功的 `main` push 都会自动创建一个 GitHub Release。Pull Request 仅执行验证和构建，不会创建 Release。

Release 使用 GitHub Actions 运行时的 **UTC 日期分钟**作为 tag，例如：

```text
202608221133
```

二进制名只含平台和架构，例如：

```text
bhtunneld_darwin_arm64
bhtunneld_linux_amd64
```

每个 Release 都附带四个目标二进制和 `checksums.txt`。如果两个工作流在同一分钟内发布，第二个 Release 会自动附加短 commit SHA，避免覆盖已有 Release。

下载后校验并运行（以 macOS Apple Silicon 为例）：

```bash
shasum -a 256 -c checksums.txt
chmod +x bhtunneld_darwin_arm64
./bhtunneld_darwin_arm64 -listen 127.0.0.1:61211
```

GitHub Actions 还提供手动触发入口用于构建检查；手动触发不会自动发布 Release。

## 启动与命令行参数

默认启动：

```bash
./bhtunneld
```

默认地址：

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-listen` | `0.0.0.0:61211` | 本地 SSH tunnel listener。默认允许本机所在内网访问。 |
| `-control` | `0.0.0.0:61212` | 浏览器 session 交接 API。默认监听所有网卡；未认证，必须通过可信网络及防火墙限制访问。 |

只允许本机 SSH 和浏览器交接的推荐启动方式：

```bash
./bhtunneld -listen 127.0.0.1:61211 -control 127.0.0.1:61212
```

默认 `-listen` 与 `-control` 都会监听所有网卡。两者必须使用不同地址。若保留 `0.0.0.0`，同一网络中可达该端口的设备可以访问对应服务；尤其是 control API 能够提交 session、读取状态与日志，必须限制在可信私网并由防火墙/安全组限制来源。

## 首次使用流程

### 1. 安装 userscript

将同级目录中的 `../client/bhap-extract.user.js` 导入 Tampermonkey 并启用。

脚本匹配 HTTPS 页面，但仅处理当前页面中：

```text
POST /client/protocol/get
```

的响应。脚本版本会以当前浏览器 `location.origin` 为基础选择 portal domain；`bhap` payload 中的 `server_addresses` 会原样传递给本机守护进程。

### 2. 启动守护进程

```bash
cd tianyue-bastion-tunnel
./bhtunneld -listen 127.0.0.1:61211
```

预期看到：

```text
[info][tunnel] SSH listener ready on 127.0.0.1:61211
```

### 3. 在 portal 中发起一次目标连接

在已登录的堡垒机页面内按正常流程点击 SSH/终端连接。userscript 捕获启动响应后，会展示包含“启动本地 Go 隧道”的面板。

点击该按钮后，脚本会向已配置的 daemon 地址发送本次会话。默认地址为：

```text
http://127.0.0.1:61212/session
```

若 daemon 在可信局域网内的另一台主机，在 portal 页面浏览器控制台设置一次：

```js
localStorage.setItem('bhapDaemonURL', 'http://192.0.2.10:61212')
```

刷新页面后 userscript 会将 `/session`、`/status` 与 `/logs/stream` 都指向该地址。恢复同机默认值：

```js
localStorage.removeItem('bhapDaemonURL')
```

远程 daemon API 未认证，务必只配置可信私网地址，并先通过防火墙或安全组限制访问。成功时面板会显示 listener 地址与 SSH 命令。

### 4. 连接本地 listener

例如默认仅本机监听时：

```bash
ssh -p 61211 root@127.0.0.1
```

账户名应以 portal 所签发的目标账号/策略为准；不要把实际账户、密码或 token 放进 shell 历史或共享终端记录。

## Session、端点与源地址

### Tunnel server 选择优先级

`internal/session.Prepare` 以如下顺序选择远端 tunnel endpoint：

1. userscript handoff 的 `server_addresses[0]`；
2. 解密参数中的 `server_addresses[0]`；
3. 解密参数中的 `proxy_addr[0]`；
4. 当前 portal `domain` 的 hostname，默认端口 `33890`。

这意味着正常路径不需要在 daemon 中配置堡垒机 IP。

### `source_ip`

握手 JSON 的 `source_ip` 优先使用解密 `getParam` 参数中的 `userip`，仅在该字段缺失或无效时使用 `127.0.0.1`。`userip` 是堡垒机为本次会话签发/审计的地址，不能以本机网卡猜测值替代。

## TLS 与 BhProto 行为

远端 tunnel 使用 TLS 1.2。某些旧堡垒机 endpoint 仅接受传统 ECDHE/CBC cipher suites，因此实现显式提供与参考客户端兼容的 Go 支持套件；证书验证仅为**已授权的内部自签名 tunnel endpoint**关闭。

建立流程如下：

1. TCP dial tunnel server；
2. TLS handshake；
3. 发送 BhProto 控制帧 `0x25 / 0x01`；
4. 发送包含会话字段的 BhProto JSON 握手帧 `0x22 / 0x02`；
5. 等待 `0x22 / 0x04` 帧，其中 body 是目标服务的首段数据（SSH 场景通常是 banner）；
6. 双向转发时，SSH 数据被封装为 `0x22 / 0x04` 帧。

运行日志只输出阶段、TLS 协商信息、帧 subtype/flags 和长度；不会输出 handshake JSON、token、BHWSID、auth key、credential 或 frame body。

## 自动重试与断线处理

### 建立前重试

本地 SSH 客户端尚未收到目标 SSH banner 前，daemon 会最多尝试 3 次建立远端 tunnel：

- 每次重新建立独立 TCP/TLS/BhProto 连接；
- 失败之间进行短退避和随机抖动；
- 首个 BhProto 响应最多等待 15 秒；
- 这样不会向 SSH 客户端暴露半截或重复的目标会话数据。

典型日志：

```text
[info][tunnel] tunnel setup attempt 1/3 failed; retrying in 1.08s
[info][tunnel] tunnel setup succeeded on retry 2/3
```

### 已建立 SSH 会话

一旦目标 banner 已经转发且 SSH 完成密钥协商，**不能**透明迁移到一条新 tunnel：新连接会有不同的 SSH 会话、加密密钥和序列号。若网络、目标服务或堡垒机中断已有 tunnel，daemon 会关闭当前本地 SSH 连接，并保留 listener 供用户重新执行 SSH。

日志会提示：

```text
local client ... closed after ...; reconnect SSH if the active session was interrupted
```

### `refresh_required`

同一 session 在 3 次建立尝试后仍失败时，状态会变为：

```text
refresh_required
```

这表示 session **可能**过期或被堡垒机拒绝，也可能是持续的网络/tunnel 故障。userscript 会提示重新在 portal 发起连接并再次点击“启动本地 Go 隧道”。成功的新 handoff 会替换内存参数并将状态恢复为 `ready`。

daemon 不会拿旧 token 自动重放 `getParam` 请求。

## 本机控制 API

所有 API 由 `-control` 提供，默认监听：`http://0.0.0.0:61212`。客户端访问时请使用 daemon 实际可达的 IP 或主机名，例如 `http://192.0.2.10:61212`；`0.0.0.0` 仅表示监听所有网卡，不能作为浏览器访问地址。

### `POST /session`

接收 userscript 的当前 browser session 并装载 tunnel 参数。

请求必须为 `application/json`，最大 16 KiB：

```json
{
  "token": "<short-lived-token>",
  "bhwsid": "<browser-session-cookie>",
  "domain": "https://bastion.example.internal",
  "server_addresses": [
    {"address": "tunnel.example.internal", "port": 33890}
  ]
}
```

成功响应：

```json
{
  "status": "ready",
  "listen": "127.0.0.1:61211"
}
```

常见响应：

| 状态码 | 含义 |
| --- | --- |
| `200` | 已获取、解密并装载 session。 |
| `400` | JSON、字段或 domain 无效。 |
| `415` | `Content-Type` 不是 `application/json`。 |
| `502` | 无法从 portal 获取或处理 `getParam`。此时应在 portal 中重新发起连接。 |

为支持浏览器跨源访问，本地 API 会回显请求的 `Origin`，并响应 Private Network Access 预检。**control API 未认证且默认可通过网络访问**：任何可达该端口的页面/客户端都可能提交 session 或读取状态、日志。必须通过主机防火墙、安全组、VPN 或隔离 VLAN 将其限制为可信来源；不要将它暴露至公共互联网。

### `GET /status`

返回非敏感运行状态：

```json
{
  "state": "ready",
  "listen": "127.0.0.1:61211",
  "generation": 3,
  "provisioned_at": "2026-08-22T10:00:00Z"
}
```

状态含义：

| 状态 | 含义 |
| --- | --- |
| `waiting_for_session` | 尚未收到成功的 browser handoff。 |
| `ready` | 当前内存 session 已装载，可接受新的本地 SSH 连接。 |
| `refresh_required` | 当前 session 在建立前重试耗尽；应重新从 portal handoff。 |

`generation` 会在每次成功 handoff 时递增，用于避免旧连接失败覆盖更新后的 session 状态。

### `GET /logs/stream`

Server-Sent Events（SSE）实时日志流：

```bash
curl -N http://127.0.0.1:61212/logs/stream
```

每条默认 SSE message 含有：

```json
{
  "id": 42,
  "time": "2026-08-22T10:00:00Z",
  "level": "info",
  "component": "tunnel",
  "message": "TLS negotiated TLS 1.2 / ..."
}
```

日志总线保留最近 500 条记录，并支持浏览器通过 `Last-Event-ID` 重连后回放。SSE 用于运行观察，不应作为安全审计系统或敏感信息存储位置。

## 日志与故障排查

| 日志位置/现象 | 常见原因 | 处理方式 |
| --- | --- | --- |
| `session provisioning failed: getParam request ...` | portal TLS/网络临时异常，或浏览器 session 已失效 | 在 portal 重新发起连接，获得新 handoff；确认本机能访问 portal。 |
| `TCP dial to tunnel server failed` | `server_addresses` 不可达、VPN/路由/防火墙问题 | 检查当前 portal payload 所提供的 endpoint 与网络可达性。 |
| `TLS handshake with tunnel server failed: EOF` | 旧 tunnel endpoint 短暂拒绝、TLS 兼容性或网络中断 | 查看后续自动重试日志；若耗尽则重新 handoff，并检查 endpoint 可达性。 |
| `BhProto control-frame write failed` | TLS 已断开或远端不接受控制帧 | 让自动重试完成；若持续失败，重新从 portal 发起连接。 |
| `tunnel handshake rejected (flags=...)` | 堡垒机拒绝 session handshake | 不共享日志 body；重新取得 fresh session，并核对授权策略。 |
| `BhProto first-response read failed` | tunnel 未在时间窗口内返回目标 banner，或远端关闭 | 等待自动重试；持续失败后刷新 browser session。 |
| `session refresh required ...` | 三次建立尝试均失败 | 在 portal 中重新连接目标，再点击 userscript 的启动按钮。 |
| `rejected local client ... no active session` | daemon 尚未装载可用 session | 先完成 browser handoff。 |
| SSH 已登录后突然断开 | 远端、堡垒机、网络或 session 中断 | 重新执行 SSH；不能透明续接旧 SSH 加密会话。 |

如果 SSH 命令中使用了 `-vvv`，或 `~/.ssh/config` 设置了 `LogLevel DEBUG3`，可能看到：

```text
debug3: obfuscate_keystroke_timing: starting: interval ~20ms
```

这是 OpenSSH 客户端的键盘时序混淆调试输出，不是 tunnel 故障。移除 `-vvv` 或改为 `LogLevel INFO` 可隐藏它。

## 安全注意事项

- `-control` 默认监听所有网卡且未认证。仅限可信私网，使用主机防火墙、安全组、VPN 或隔离 VLAN 限制来源；单机使用时请显式改为 `127.0.0.1:61212`。
- 优先使用 `-listen 127.0.0.1:...`，仅在可信内网共享 listener 时才使用 `0.0.0.0`。
- TLS 证书校验关闭和旧 cipher 支持仅适用于当前已授权、自签名的内部堡垒机 tunnel endpoint；不要复制到普通互联网服务。
- token、BHWSID、`auth_key`、`credential`、解密后的参数和握手 JSON 都属于敏感会话材料。不要打印、提交、上传或长期保存。
- 关闭 daemon 后，内存中的 session 参数即被清除；重新启动后必须重新 browser handoff。

## 开发与验证

完整验证：

```bash
go test ./...
go vet ./...
go build -o bhtunneld ./cmd/bhtunneld
```

测试覆盖 RC4/参数准备、BhProto 帧长度、握手 JSON 编码、TLS 配置、建立前重试、状态流转、handoff 参数校验与状态接口。

建议的手工验收：

1. 启动 daemon 并打开 `GET /status`，确认初始状态为 `waiting_for_session`。
2. 从 portal 完成一次 userscript handoff，确认状态变为 `ready`。
3. 连接本地 SSH listener，确认日志依次出现 TCP、TLS、控制帧、JSON handshake 和 `TLS/BhProto tunnel established`。
4. 重新执行 SSH，确认每条本地 SSH 连接都会建立独立 tunnel。
5. 在 session 失效或 endpoint 不可用时，确认建立前重试最多 3 次，并在耗尽后看到 `refresh_required` 提示。

## 已知限制

- 当前实现面向 SSH/TCP 透明转发的已授权使用场景；目标服务和 portal 必须支持已实现的 BhProto 交互方式。
- 无法透明恢复已经进入 SSH 加密传输阶段的连接；断线后需要 SSH 客户端重连。
- session 只保存在内存中，不会写盘持久化。
- 日志总线是进程内最近 500 条消息的便捷观测机制，不保证慢 SSE 消费者不会丢失消息。
