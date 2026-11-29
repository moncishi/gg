# AGENTS.md

## 项目基线

`gg` 是纯 Go 的 Linux 进程级透明代理工具，通过 ptrace 拦截子进程网络系统调用，再由本地代理和可插拔 Dialer 转发流量。

- 工具链以 `go.mod` 的 Go 1.27 为准。
- 支持 Linux amd64、arm、arm64；不支持 Linux/386。
- 文档导航见 [docs/README.md](docs/README.md)，文档维护策略见 [sort-out.config.txt](sort-out.config.txt)。

## 硬约束

1. **协议注册**：新增 Dialer 时按需要在包 `init()` 中注册分享链接与 Clash creator，并在 `main.go` 添加空导入；漏掉空导入不会激活注册。
2. **UDP 契约**：声明支持 UDP 的 Dialer，其 `Dial("udp", ...)` 返回值必须同时实现 `net.PacketConn`；relay 还要求 `LocalAddr()` 可断言为 `*net.UDPAddr`。
3. **缓存契约**：`Dialer.Link()` 必须能重新解析；节点名称通过 URL fragment 提取，用于三节点缓存和同名恢复。
4. **依赖替换**：保留 `go.mod` 中 Cobra/pflag fork 与 AnyTLS 的 `replace`，除非明确验证替代方案。
5. **测试隔离**：单元测试不依赖公网或真实节点；手工测试使用临时 `XDG_CONFIG_HOME`，避免污染用户配置和缓存。
6. **凭据红线**：真实订阅、节点密码、密钥等凭据值绝不写入文档或提交入库。
7. **文档约定**：文档全部入库；`README_zh.md` 是双语 README 的权威源。协议矩阵、业务流程和测试方式分别由对应文档单源维护。
8. **uTLS 构建标签**：编译或安装支持 VLESS `xtls-rprx-vision` 的二进制必须加 `-tags with_utls`（激活 `sing-vmess` 对 `github.com/metacubex/utls` 的 Vision 注册）。

## 当前验证基线

- `go test -tags with_utls ./...`：通过。
- `go build -tags with_utls ./...`：通过。
- `go vet ./...`：未通过，现有问题为：
  - `dialer/shadowsocks/shadowsocks.go` 的自赋值；
  - `tracer/stop_handler.go` 三处 `reflect.SliceHeader` 警告。
- `gofmt -l .`：当前输出 `cmd/infra/su.go`、`cmd/subscription_test.go`、`proxy/tcp.go`。
- Release 工作流按 `go.mod` 工具链并带 `-tags with_utls` 执行交叉构建、amd64 单测与冒烟测试。

未解决项集中记录在 [docs/todo.md](docs/todo.md)。修复后更新本基线，不在这里追加事件历史。

## 工作入口

| 主题 | 权威文档 |
| --- | --- |
| 架构、模块职责、协议支持矩阵 | [docs/architecture.md](docs/architecture.md) |
| 配置语义、订阅与缓存业务流程 | [docs/business-logic.md](docs/business-logic.md) |
| 测试命令、写法、环境与覆盖边界 | [docs/testing.md](docs/testing.md) |
| AI 非交互操作与排障 | [docs/ai-guide.md](docs/ai-guide.md) |
| 协议/订阅长期排障经验 | [docs/subscription-and-protocol-notes.md](docs/subscription-and-protocol-notes.md) |
| 当前待办 | [docs/todo.md](docs/todo.md) |

## 变更验收

1. 先运行相关包测试，再运行 `go test ./...` 和 `go build ./...`。
2. 运行 `go vet ./...` 与 `gofmt -l .`；区分既有基线问题和新增问题，不引入新的告警或格式差异。
3. 涉及真实握手、UDP、ptrace 或生命周期的改动，按测试文档补充本地 fake/服务端测试及必要的手工端到端验证。
4. 按 `sort-out.config.txt` 的更新时机同步文档；文档增删或职责变化时同步索引和配置。
