# gg 业务逻辑文档

## 1. 配置体系与优先级

配置文件搜索路径（按优先级从高到低，见 [cmd/config.go](../cmd/config.go)）：
1. `$XDG_CONFIG_HOME/gg/config.toml`（默认 `$HOME/.config/gg/config.toml`）
2. `$HOME/.ggconfig.toml`
3. `/etc/ggconfig.toml`

参数覆盖优先级：**命令行 Flag > 配置文件 > 结构体 `default` 标签默认值**。

核心配置结构（[config/config.go](../config/config.go)）：
- `node`：直接指定单节点分享链接（若未启用第一级链式前置，设置后不走订阅；启用第一级时作为第二级落地）。
- `dialer_proxy`：直接指定第一级前置跳板链接（覆盖 `front_subscription`）。
- `front_subscription.*`：第一级前置快选订阅（`link`、`user_agent` 默认 `clash.meta`、`region_filter_enabled`、`region`、`select` 默认 `fastest`、`cache_last_node`）；`link` 与 `dialer_proxy` 均为空时跳过第一级。
- `subscription.link`：第二级（或单跳）订阅地址。
- `subscription.user_agent`：拉取订阅时携带的 HTTP `User-Agent`（如 `clash.meta`）。
- `subscription.region_filter_enabled`：地区过滤开关（默认 `false`）。
- `subscription.region`：地区匹配规则，仅在开关开启且非空时生效，支持逗号分隔多关键词（如 `香港,新加坡`）及大小写不敏感正则（如 `香港|HK`）。
- `subscription.select`：节点选择策略，支持 `first`（默认，选第一个可用节点）或 `manual` / `select`（交互式选择）。
- `subscription.cache_last_node`：是否启用节点缓存与 Fallback（默认 `true`）。
- `cache.front_subscription.*` / `cache.subscription.*`：分别缓存第一级前置与第二级落地的 `last_node` / `fallback_1` / `fallback_2`。
- `allow_insecure`：是否跳过 TLS 证书验证（默认 `false`）。
- `no_udp` / `proxy_private`：是否禁用 UDP、是否代理 IPv4 私有地址（均默认 `false`）。
- `test_node_before_use` / `test_mode` / `test_timeout` / `test_url`：使用前是否测速（默认 `true`）、测速模式（`fast` 默认 / `ping` / `http`）、超时秒数（默认 `5`）与探测 URL（`generate_204`）。

---

## 2. 节点获取与三节点 Fallback 业务流程

下图描述默认的 `test_node_before_use=true` 流程；关闭该开关时，单节点、缓存和订阅选择都会跳过连通性测速，`first` 模式直接取首个节点。

```mermaid
flowchart TD
    Start([启动 gg]) --> HasNode{是否指定 node?}
    HasNode -- 是 --> UseNode[直接解析并测速该节点]
    HasNode -- 否 --> HasSub{是否配置 subscription.link?}
    HasSub -- 否 --> AskInput[交互输入单节点链接]
    HasSub -- 是 --> CheckCache{cache_last_node=true 且非 --select?}

    CheckCache -- 是 --> TryCache["依次尝试 last_node -> fallback_1 -> fallback_2<br/>(校验地区过滤 + 连通性测速)"]
    TryCache -- 命中可用节点 --> Ready([返回 Dialer 开始代理])
    TryCache -- 全部失败 --> WarnRepull["输出提醒: All cached nodes failed, re-pulling..."]
    WarnRepull --> PullSub

    CheckCache -- 否 --> PullSub["携带 User-Agent 拉取订阅<br/>依次尝试 SIP008 / Clash YAML / Base64"]
    PullSub --> Filter["按 region_filter_enabled & region 过滤节点"]
    Filter --> Prioritize["按原缓存节点名称(若有)优先排序"]
    Prioritize --> SelectMode{选择策略}
    SelectMode -- first --> FirstTest[并发测速取首个可用节点]
    SelectMode -- manual/--select --> ManualUI[全量测速并弹出交互选择]
    FirstTest --> SaveCache[刷新 last_node / fallback_1 / fallback_2 缓存]
    ManualUI --> SaveCache
    SaveCache --> Ready
```

### 关键业务规则

1. **三节点缓存与降级**（[cmd/dialer.go](../cmd/dialer.go)）：
   - 最多缓存 3 个节点：`last_node`（主节点）、`fallback_1`（备用 1）、`fallback_2`（备用 2）。
   - 启动时依次检查地区匹配与连通性：主节点不可用时自动切到 `fallback_1`，再不可用切到 `fallback_2`。
   - 地区不匹配的缓存会被跳过；所有缓存均不可用时重新拉取订阅。仅在地区匹配但连通性均失败时输出 `All cached nodes ... failed` 提醒，无匹配缓存时直接重拉。
2. **重拉按名称优先恢复**：
   - 订阅重拉后节点名称通常不变、仅底层端口或参数可能变化。系统从原 3 个缓存链接的 `#fragment` 提取节点名，在新拉取的节点列表中优先匹配同名节点排在前面，并自动将更新后的链接写回 `last_node` / `fallback_1` / `fallback_2`。
3. **命令行 `-s` 临时订阅保护**：
   - 若通过 `-s` 传入与配置文件不同的订阅链接，本次运行自动关闭 `cache_last_node`，避免污染原有配置缓存。

---

## 2.5 两级链式代理与高并发 Ping 快选

1. **第一级触发与跳过规则**（[cmd/dialer.go](../cmd/dialer.go)）：
   - 当 `dialer_proxy` 与 `front_subscription.link` 均为空时，**完全跳过第一级**，按第 2 节单跳流程执行。
   - 任一非空时进入两级链式模式（`第一级前置 -> 第二级落地`）。
2. **第一级快选与并发 Ping**：
   - `concurrentPingDialers` 以 32 并发调用 `dialer.PingNode`（TCP 系为 1-RTT TCP 握手；`hy2` 为 ICMP + TCP 回退，2 秒超时）并按延迟升序排序。
   - 若 `cache.front_subscription` 有匹配地区规则且 Ping 可达的缓存节点，优先按延迟使用；全部不可达时重拉 `front_subscription.link`。
3. **两级组合探测与退出顺序**：
   - 按**第二级优先级在外层、第一级最速节点在内层**的顺序组合（尽量保住同一落地出口 IP），跳过自环（`front.Link() == exitLink`）及不支持做落地的 `hysteria2`（`dialer.SupportsChainedExit`）。
   - 每组链路通过 `TestWithTimeout` 做端到端 HTTP 连通性校验（默认 5 秒超时）；成功后刷新对应缓存。
4. **单跳模式测速策略**：
   - `test_mode=fast`（默认）：先全量并发 Ping 排序，再按 4 路并发短超时 HTTP 校验，过滤信息节点并返回最低延迟可用节点。
   - `test_mode=ping`：仅做并发 Ping；`test_mode=http`：直接并发 HTTP 校验。

---

## 3. 订阅拉取与地区过滤逻辑

实现位于 [cmd/subscription.go](../cmd/subscription.go)：
1. **请求头控制**：`fetchSubscription` 在 `subscription.user_agent` 非空时设置 `User-Agent` 请求头，并校验 HTTP 2xx 状态码。
2. **格式自动探测**：依次尝试 `SIP008` JSON → `Clash` YAML（`proxies:`）→ `Base64` 逐行分享链接。
3. **地区过滤**（`matchRegion` / `filterDialersByRegion`）：
   - `region_filter_enabled = false` 或 `region` 为空时不过滤；
   - 启用后按逗号拆分多个规则，每段按大小写不敏感正则匹配节点名（正则非法时自动降级为子串匹配），记录跳过日志与命中统计。

---

## 4. `gg config` 交互式订阅向导

当在交互式终端中执行 `gg config -w subscription.link=<url>`（或 `subscription=<url>`）、`gg config -w front_subscription.link=<url>`（或 `front_subscription=<url>`），以及 `gg config --wizard`（`-W`）时（[cmd/config.go](../cmd/config.go)）：
1. 写入订阅链接后自动进入向导：
   - 提示输入 `User-Agent`（默认 `clash.meta`）；
   - 提示输入地区过滤关键词（留空则关闭过滤，非空则自动启用 `region_filter_enabled=true`）；
2. 拉取并过滤节点后先执行并发 Ping 测速，按延迟升序展示节点及 `[XX ms]`；
3. **第一级前置订阅**支持一键自动缓存最快前 3 个节点或手动挑选；**第二级落地订阅**提供可搜索的交互列表依次选择最多 **3 个优先节点**（主节点、Fallback 1、Fallback 2，后两步支持选择 `[跳过 / 完成]`），并将最终结果持久化到 `config.toml`。

---

## 5. 进程代理运行逻辑

1. **权限与提权检查**（[cmd/cmd.go](../cmd/cmd.go)）：
   - 若被代理命令为 `sudo` 或 `su`，自动处理提权；
   - 检查内核 `ptrace_scope` 与二进制 capabilities。
2. **流量策略控制**：
   - `--noudp` / `no_udp`：禁用 UDP 转发；若所选节点本身不支持 UDP，也会自动提示并跳过非 DNS UDP 流量。
   - `--proxyprivate` / `proxy_private`：控制 IPv4 私有/局域网地址是否代理；当前 IPv6 私网不受该开关拦截，地址投影链路见 [架构文档](architecture.md)。
3. **生命周期管理**：
   - 正常退出时透传被跟踪子进程的退出码。
   - 收到 `SIGINT` / `SIGTERM` 等信号后取消上下文；当前实现会 detach 被跟踪进程，返回退出码 `1` 和 `context.Canceled`，不会等待原命令正常退出或透传其退出码。
