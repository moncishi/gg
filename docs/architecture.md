# gg 系统架构文档

## 1. 概述

`gg`（go-graft）是一个纯 Go 实现的进程级透明代理工具：通过 Linux `ptrace` 拦截指定子进程的网络系统调用，将目标流量透明重定向到本地动态端口的透明代理，再通过可插拔的协议拨号器（Dialer）经由上游代理节点转发。

---

## 2. 分层架构

```mermaid
flowchart TB
    CLI["CLI 与配置层 (cmd/ , config/)"]
    Dialer["协议与拨号器层 (dialer/)"]
    Tracer["系统调用拦截层 (tracer/)"]
    Proxy["本地透明代理层 (proxy/)"]
    Infra["公共工具与数据结构 (common/ , infra/)"]

    CLI --> Dialer
    CLI --> Tracer
    Tracer --> Proxy
    Proxy --> Dialer
    CLI -.-> Infra
    Proxy -.-> Infra
```

### 2.1 目录与模块职责

| 模块 | 目录 / 文件 | 核心职责 |
| :--- | :--- | :--- |
| **入口与注册** | [main.go](../main.go) | 通过空导入注册所有协议拨号器并启动 `cmd.Execute()`。 |
| **CLI 与订阅调度** | [cmd/](../cmd) | Cobra 命令解析、`gg config` 管理与向导、两级订阅拉取/解析/过滤、并发 Ping 测速与链式/Fallback 调度。 |
| **配置模型与绑定** | [config/](../config) | 定义 `Params` / `FrontSubscription` / `Subscription` / `CacheSubscription` 结构，基于 Viper 与反射标签实现默认值绑定与校验。 |
| **拨号器与协议栈** | [dialer/](../dialer) | 统一 `dialer.Dialer` 抽象，提供 `FromLinkRegister` 与 `FromClashRegister` 两种注册机制、`GlobalOption.NextDialer` 两级链式透传、[dialer/ping.go](../dialer/ping.go) 并发 Ping 探测，及 TLS/uTLS/Reality/WS/gRPC/SimpleObfs 传输层。 |
| **进程拦截器** | [tracer/](../tracer) | 以 `Ptrace: true` 启动目标子进程，拦截 `connect`/`sendto` 等网络系统调用，将目标地址投影到回环/保留地址并改写为本地代理端口。 |
| **本地透明代理** | [proxy/](../proxy) | 监听系统分配的随机端口（`ListenAndServe(0)`），维护回环/保留 IP 与真实目标地址的映射表，通过 `dialer` 建立 TCP/UDP 转发。 |
| **公共基础设施** | [common/](../common)、[infra/](../infra) | Base64/KV 转换等工具函数、前缀树（`trie`）及 MTU 查找树（`ip_mtu_trie`）。 |

---

## 3. 协议扩展架构 (`dialer/`)

所有协议在各自包的 `init()` 中向 `dialer` 注册创建函数，由 [main.go](../main.go) 统一导入激活：

- **分享链接注册**：`dialer.FromLinkRegister(scheme, creator)`
- **Clash 节点注册**：`dialer.FromClashRegister(typeName, creator)`

当前已注册协议：

| 协议 | 分享链接 (`scheme`) | Clash 节点 (`type`) | 传输 / 特性支持 | 实现位置 |
| :--- | :--- | :--- | :--- | :--- |
| **AnyTLS** | `anytls` | `anytls` | uTLS 指纹、Padding、Session 复用、UoT UDP | [dialer/anytls](../dialer/anytls/anytls.go) |
| **Hysteria2** | `hy2`, `hysteria2` | `hysteria2` | QUIC TCP/UDP、自动重连（仅支持单跳或链式第一级，不支持作为链式第二级落地；暂不支持 `obfs`） | [dialer/hysteria2](../dialer/hysteria2/hysteria2.go) |
| **VLESS** | `vless` | `vless` | `tcp`/`ws`/`grpc`、uTLS、`xtls-rprx-vision`、Reality | [dialer/v2ray](../dialer/v2ray/v2ray.go) |
| **VMess** | `vmess` | `vmess` | `tcp`/`ws`/`grpc` + TLS/XTLS | [dialer/v2ray](../dialer/v2ray/v2ray.go) |
| **Trojan** | `trojan`, `trojan-go` | `trojan` | TLS、WebSocket、gRPC | [dialer/trojan](../dialer/trojan/trojan.go) |
| **Shadowsocks** | `ss`, `shadowsocks` | `ss` | AEAD、SS2022 (`2022-blake3-*`)、`simple-obfs`；不支持传统 Stream Ciphers | [dialer/shadowsocks](../dialer/shadowsocks/shadowsocks.go) |
| **ShadowsocksR** | `ssr`, `shadowsocksr` | `ssr` | SSR 协议与混淆 | [dialer/shadowsocksr](../dialer/shadowsocksr/shadowsocksr.go) |
| **SOCKS / HTTP** | `socks`, `socks4`, `socks4a`, `socks5`, `http`, `https` | `socks5`, `http` | 标准代理协议 | [dialer/socks](../dialer/socks/socks.go)、[dialer/http](../dialer/http/http.go) |

传输层增强（[dialer/transport/tls/utls.go](../dialer/transport/tls/utls.go)）：
- `DialUTLS`：支持 `chrome` / `firefox` / `safari` / `ios` / `android` / `edge` / `random` 等 uTLS 指纹。
- `DialReality`：基于 `github.com/metacubex/utls` 实现 X25519 ECDH + HKDF-SHA256 + AES-GCM `SessionId` 认证与服务端 Ed25519 临时证书 HMAC 校验。

---

## 4. 透明代理与系统调用拦截链路

1. `tracer.New` 启动 `proxy.ListenAndServe(0)`：操作系统分配空闲 TCP 端口，随后在同一端口启动 UDP 监听（**不占用 7890 等固定端口**）。
2. `tracer` 以 `Ptrace: true` 启动目标命令子进程并进入 `trace()` 循环。
3. 当子进程发起 `connect`/`sendto`：
   - 跳过回环地址（非 DNS）；IPv4 在未开启 `--proxyprivate` 时还会跳过私有地址，当前 IPv6 私网不受该开关拦截；
   - 将真实目标地址通过 `proxy.AllocProjection` 映射到回环/保留 IP，并将目标端口改写为 `proxy.TCPPort()` / `proxy.UDPPort()`；
   - `proxy` 接到连接后通过 `GetProjection` 还原真实目标地址，并调用上游 `dialer.Dial(network, addr)` 完成转发。
