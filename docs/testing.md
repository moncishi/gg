# gg 测试文档

## 1. 工具链与常用命令

`go.mod` 声明 Go 1.27，本地验证应使用兼容工具链。

```bash
# 全量单元测试（构建支持 VLESS Vision uTLS 的完整能力需带 -tags with_utls）
go test -tags with_utls ./...

# 静态检查与构建
go vet -tags with_utls ./...
go build -tags with_utls ./...

# 格式检查；正常应无输出
gofmt -l .
```

协议和订阅改动可先运行较集中的回归测试：

```bash
go test -tags with_utls -v ./cmd ./config ./proxy ./infra/trie \
  ./dialer/anytls ./dialer/hysteria2 ./dialer/v2ray \
  ./dialer/shadowsocks ./dialer/transport/tls
```

仓库没有既定的 golangci-lint 或 staticcheck 配置，不把额外 lint 工具作为强制要求。

## 2. 现有测试矩阵

| 测试文件 | 主要覆盖 | 外部条件 |
| --- | --- | --- |
| `cmd/subscription_test.go` | 地区过滤、User-Agent、配置绑定、名称优先排序、缓存读取 | 本地 `httptest`，无公网 |
| `cmd/chain_test.go` | `front_subscription`/`test_mode`/`test_timeout` 配置绑定、`NextDialer` 链式透传与 `hy2` 落地拒绝、`ExtractServerAddr`/并发 Ping 排序、按落地优先级链式选路与自环跳过、空第一级跳过 | 本地回环 TCP / HTTP 代理，无公网 |
| `dialer/anytls/anytls_test.go` | 分享链接与 Clash 构造、协议元数据 | 无真实 AnyTLS 服务 |
| `dialer/hysteria2/hysteria2_test.go` | URL/Clash 构造、`net.PacketConn` 适配 | 内存 fake，无 QUIC 网络 |
| `dialer/v2ray/v2ray_test.go` | VLESS WebSocket、Reality/Vision 构造与元数据 | 不执行真实拨号 |
| `dialer/transport/tls/reality_test.go` | 指纹映射、Reality 参数解码、uTLS 握手与读写 | 本地回环 TCP |
| `dialer/shadowsocks/ss2022_test.go` | SS2022 URL 往返、key 构造与错误长度 | 无真实 SS 服务 |
| `proxy/udp_test.go` | 非 `net.PacketConn` 的关闭、报错与映射清理 | `net.Pipe` |
| `infra/trie/trie_test.go` | 前缀匹配 | 无 |

当前验证基线记录在 [AGENTS.md](../AGENTS.md)，本文不复制每次运行结果。

## 3. 测试写法约定

- 使用标准库 `testing`，现有测试均为同包测试；错误处理使用 `t.Fatal` / `t.Fatalf`。
- 多输入场景优先表驱动，必要时使用 `t.Run` 命名子用例。
- 网络逻辑优先使用 `httptest`、`net.Pipe` 和 fake 类型，不让单元测试依赖公网或真实代理节点。
- `cmd` 测试会临时改写并恢复全局 `config.ParamsObj`；涉及该全局状态的测试不要盲目使用 `t.Parallel`。
- 新增错误路径时同时验证资源关闭和状态清理，而不只检查返回错误。

## 4. 环境要求

- 单元测试不需要 root、capabilities 或 ptrace；部分测试需要回环网络。
- 冷缓存首次下载模块需要网络。
- 完整构建和手工运行应以 Linux amd64、arm 或 arm64 为基线，tracer 没有 Linux/386 寄存器实现。

## 5. 手工端到端验证

真实代理运行需要有效上游节点、目标网络及可用的 ptrace 环境。默认启动前探测会访问公网，可用 `--testnode=false` 跳过探测，但真实代理流量仍需要有效节点。

使用临时配置目录，避免测试污染用户订阅与缓存：

```bash
export XDG_CONFIG_HOME="$(mktemp -d)"
go build -o /tmp/gg .
/tmp/gg --debug true
```

Yama `ptrace_scope` 为 0/1 时通常可直接运行；为 2 时需要有效且许可的 `CAP_SYS_PTRACE`，为 3 时拒绝运行。需要 capability 时按项目提示为构建出的二进制设置：

```bash
sudo setcap cap_net_raw,cap_sys_ptrace+ep /tmp/gg
```

不要把 capability 设置到仓库内未审查的二进制，也不要在文档中写入真实订阅、节点或凭据。

## 6. 覆盖边界

- AnyTLS 尚未自动化验证真实 TLS session、TCP/UoT UDP 数据面。
- Hysteria2 未自动化验证真实 QUIC；VLESS 未自动化验证真实 WS/Reality 会话。
- 缓存测试未覆盖主节点失败后的 Fallback 和全部失败后的重拉。
- 当前没有 tracer/ptrace 自动化端到端测试。

对应待办集中维护在 [todo.md](todo.md)。

## 7. CI / Release

`.github/workflows/release.yml` 当前执行 Linux amd64、arm64、armv5/6/7 的 `CGO_ENABLED=0` 交叉构建、UPX 和 amd64 `--version` 冒烟，不自动执行 `go test`、`go vet` 或 lint。

工作流声明的 Go 1.18 与 `go.mod` 的 Go 1.27 不一致；在对齐前，不能把该工作流视为当前工具链的完整验证。
