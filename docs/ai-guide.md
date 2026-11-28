# gg 配置与使用指引（AI Agent 版）

本文档面向需要在命令行或自动化环境中配置、调试和调用 `gg` 的 AI Agent。

---

## 1. 核心特性速览

- **无固定监听端口**：`gg` 使用系统自动分配的空闲端口（`ListenAndServe(0)`），通过 `ptrace` 拦截子进程流量，不会占用 `7890` 等本机端口。
- **非交互安全**：当标准输入不是 TTY（如 AI 终端/管道/CI）时，`gg config -w subscription.link=...` / `front_subscription.link=...` **不会阻塞**在交互式向导上，可直接脚本化配置。
- **两级订阅链式代理**：支持第一级前置快选订阅（`front_subscription`）→ 第二级 3 优先级落地订阅（`subscription`）。未配置 `front_subscription.link` 与 `dialer_proxy` 时自动跳过第一级，走单跳直连模式。
- **高并发 Ping 测速**：默认 `test_mode=fast`（32 并发 1-RTT TCPing / Hy2 ICMP 排序 + 5 秒超时代理验证），避免逐个 15 秒干等。
- **三节点自动 Fallback**：`cache.subscription.last_node` → `fallback_1` → `fallback_2` 依次探测，全部失效才重拉订阅并按原节点名优先恢复（链式模式下自动跳过不支持做落地的 `hysteria2`）。

---

## 2. 标准配置流程（非交互式）

### 2.1 查看当前配置

```bash
gg config
```

配置文件默认路径为 `$XDG_CONFIG_HOME/gg/config.toml`（通常为 `~/.config/gg/config.toml`）。

### 2.2 配置订阅、User-Agent 与地区过滤

```bash
# 1. 设置订阅链接（非 TTY 环境下不会进入交互向导）
gg config -w subscription.link="https://example.com/sub"

# 2. 设置拉取订阅的 User-Agent（Clash/Mihomo 订阅推荐 clash.meta）
gg config -w subscription.user_agent="clash.meta"

# 3. 开启并配置地区过滤（支持逗号分隔多关键词或大小写不敏感正则）
gg config -w subscription.region_filter_enabled=true
gg config -w subscription.region="美国"
# 多地区示例：
# gg config -w subscription.region="香港,新加坡"
# 正则示例：
# gg config -w subscription.region="香港|HK|新加坡|SG"
```

### 2.3 配置第一级前置订阅（可选：两级链式代理）

仅当需要通过机场中转再连到自有落地节点时配置；**留空或 `unset` 则自动跳过第一级**：

```bash
# 1. 设置第一级前置订阅（非 TTY 下不会阻塞向导）
gg config -w front_subscription.link="https://example.com/front-sub"

# 2. User-Agent（默认 clash.meta）与选择策略（默认 fastest）
gg config -w front_subscription.user_agent="clash.meta"
gg config -w front_subscription.select=fastest

# 3. 可选：第一级地区过滤
gg config -w front_subscription.region_filter_enabled=true
gg config -w front_subscription.region="香港,新加坡,日本"

# 如需关闭第一级（恢复单跳），清空链接即可：
gg config -u front_subscription.link
```

### 2.4 常用行为开关

```bash
# 使用前测速（默认 true；关闭可跳过探测直接用首个匹配节点）
gg config -w test_node_before_use=true

# 测速模式：fast（默认：并发 Ping 排序 + 短超时 HTTP 校验）| ping（仅并发 Ping）| http（全量 HTTP 探测）
gg config -w test_mode=fast

# 连通性测试超时（秒，默认 5）
gg config -w test_timeout=5

# 可选：直接指定单个前置跳板链接（覆盖 front_subscription）
gg config -w dialer_proxy=""

# 节点缓存与 3 节点 Fallback（默认 true）
gg config -w subscription.cache_last_node=true
gg config -w front_subscription.cache_last_node=true

# 选节点模式：first（自动选首个可用）或 manual（交互式选择，AI 环境保持 first）
gg config -w subscription.select=first

# 允许自签/不安全 TLS 证书（按需）
gg config -w allow_insecure=false

# 是否代理 IPv4 私有/局域网地址（默认 false；当前不拦截 IPv6 私网）
gg config -w proxy_private=false

# 是否禁用 UDP 转发（默认 false）
gg config -w no_udp=false
```

> 人工在交互式 TTY 下可随时运行 `gg config --wizard`（或 `-W`）重新打开第一级/第二级交互向导。

### 2.5 重置某个配置项

```bash
gg config -u subscription.region
```

---

## 3. 验证与运行命令

### 3.1 仅测试节点拉取、过滤与连通性（不执行业务命令）

默认情况下 `gg` 仅输出 `ERROR` 级别日志；排查问题时请加上 `--debug`（或 `-vv`）：

```bash
gg --debug true
```

观察日志中的关键字段：
- `Using config file: ...`：确认加载的配置文件路径。
- `Pulling level-1 front subscription...` / `Ping tested X/Y reachable (best: ... XXms)`：确认第一级拉取与并发 Ping 测速耗时/最优节点。
- `Region filter "..." matched X/Y nodes`：确认地区过滤命中数。
- `Use chained node: <front> -> <exit>`：确认两级链式代理最终选中的链路。
- `Use the cached node: ...` 或 `Use the node: ...`：确认单跳模式最终选中的节点。
- `Cached node #1 (...) failed, trying next fallback...`：触发了备用节点降级。
- `All cached nodes (primary + fallbacks) failed, re-pulling subscription...`：3 个缓存节点均失效并已重拉订阅。

### 3.2 代理执行命令

```bash
gg curl -I https://www.google.com
gg git clone https://github.com/example/repo.git
```

### 3.3 临时指定单节点或临时订阅（不污染主缓存）

```bash
# 临时使用单节点链接
gg -n "anytls://password@host:443?sni=example.com#HK" curl -I https://api.ipify.org

# 临时使用其他订阅（会自动禁用本次 cache_last_node）
gg -s "https://other.example.com/sub" curl -I https://api.ipify.org

# 临时启用两级链式前置订阅（不修改主配置文件缓存）
gg --front-subscription "https://example.com/front-sub" curl -I https://api.ipify.org

# 临时指定单跳前置跳板节点（第一跳 -> 主配置第二跳落地）
gg --dialer-proxy "anytls://password@front.example.com:443?sni=front.example.com#HK" curl -I https://api.ipify.org
```

---

## 4. 完整 `config.toml` 示例

```toml
allow_insecure = false
dialer_proxy = ""
no_udp = false
proxy_private = false
test_mode = "fast"
test_node_before_use = true
test_timeout = 5
test_url = "https://connectivitycheck.gstatic.com/generate_204"

[front_subscription]
link = ""
user_agent = "clash.meta"
region_filter_enabled = false
region = ""
select = "fastest"
cache_last_node = true

[subscription]
link = "https://example.com/sub"
user_agent = "clash.meta"
region_filter_enabled = true
region = "美国"
select = "first"
cache_last_node = true

[cache.front_subscription]
last_node = ""
fallback_1 = ""
fallback_2 = ""

[cache.subscription]
last_node = ""
fallback_1 = ""
fallback_2 = ""
```

---

## 5. 常见故障排查（AI 快速定位）

| 现象 | 原因与处理 |
| :--- | :--- |
| `Region filter "..." matched 0/... nodes` | 地区关键词未命中或订阅内节点协议不支持；用 `gg -vv true` 查看被跳过的原因（`unexpected link type` 或 `skip node ... by region filter`）。 |
| `GetDialer: Get "...": EOF` 或返回 HTML | 订阅服务器校验 `User-Agent`；尝试设置 `gg config -w subscription.user_agent=clash.meta` 或 `front_subscription.user_agent=clash.meta`。 |
| `initialize vision: vision: not a valid supported TLS connection: *tls.UConn` | 二进制构建时缺少 `-tags with_utls`；重新执行 `go build -tags with_utls -o /usr/local/bin/gg .`。 |
| `skip level-2 node ... (hysteria2): unsupported as chained exit` | 正常保护行为：Hysteria2 基于 UDP/QUIC，不能作第二级链式落地；第二级应保留 TCP 系节点（如 VLESS Reality / Trojan / SS / AnyTLS）。 |
| 链式模式下报 `reality: server certificate verification failed` | 第一级中转服务端开启了 TLS SNI 嗅探改写（如把 Reality 的 `sni` 劫持直连到了目标伪装站）；更换无 SNI 劫持的第一级订阅，或第二级改用非伪装 SNI 的协议。 |
| `ptrace_scope` / capability 报错 | 按报错提示配置内核 `kernel.yama.ptrace_scope = 1` 或执行 `sudo setcap cap_net_raw,cap_sys_ptrace+ep <gg路径>`。 |
| 旧缓存节点不符合新地区规则 | 系统会自动跳过不匹配 `region` 的缓存并重拉；如需强制清空缓存，执行 `gg config -u cache.subscription.last_node` / `cache.front_subscription.last_node` 等。 |
| 需要人工交互配置订阅 | 在真实 TTY 终端运行 `gg config -W`（或 `gg config -w front_subscription=<url>` / `subscription=<url>`）进入交互向导。 |
