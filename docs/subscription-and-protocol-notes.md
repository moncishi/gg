# gg 协议与订阅排障笔记

本文只记录长期有效的兼容性限制和排障经验。当前协议、scheme、Clash 类型与传输能力以 [架构文档](architecture.md) 为准，业务流程以 [业务逻辑文档](business-logic.md) 为准。

## 1. 协议兼容性限制

- **Shadowsocks**：当前接受 AEAD 与 Shadowsocks 2022 cipher，不接受 `aes-256-cfb`、传统 `chacha20` 等 Stream Ciphers。出现 `unsupported shadowsocks encryption method` 时，应先核对 cipher，而不是按已支持协议继续排查网络。
- **Hysteria2**：暂不支持 `obfs`；非空且非 `none` 的 obfs 配置会被拒绝。
- **VLESS Reality / Vision**：解析成功不代表真实握手或数据面已验证。自动化覆盖边界见 [测试文档](testing.md)。
- **UDP**：声明支持 UDP 的 Dialer 仍须满足 `net.PacketConn` 和 UDP 地址契约，否则连接会被代理层关闭。开发与验证要求见 [AGENTS.md](../AGENTS.md)。

## 2. 订阅没有可用节点

1. 使用 `gg --debug true` 或 `gg -vv true` 查看解析、跳过和过滤日志。
2. 若订阅请求返回 EOF、HTML 或非 2xx 响应，尝试设置 Clash/Mihomo 兼容的 User-Agent：

   ```bash
   gg config -w subscription.user_agent=clash.meta
   ```

3. 若日志出现 `unexpected link type`，说明订阅中的节点协议或 Clash 类型未注册；先对照架构文档的支持矩阵。
4. 地区过滤发生在节点解析之后。不支持的节点会先被跳过，因此最终可能看到 `matched 0/0`，这不代表原始订阅没有节点。

## 3. 地区过滤匹配不符合预期

- 过滤匹配的是节点名称，不是服务器地址或实际地理位置。
- 多个规则可用逗号分隔；每段按大小写不敏感正则匹配，非法正则降级为子串匹配。
- `region_filter_enabled=false` 或 `region` 为空时不过滤。
- 排查时先临时关闭过滤，确认订阅本身能解析出节点，再逐步缩小规则：

  ```bash
  gg config -w subscription.region_filter_enabled=false
  ```

## 4. 缓存与重拉现象

- 地区不匹配的缓存会被跳过；所有缓存都不匹配时直接重拉订阅，不输出连通性失败提醒。
- 地区匹配但所有缓存连通性失败时，会输出 `All cached nodes ... failed` 后重拉。
- 通过 `-s` 使用与配置文件不同的临时订阅时，本次运行自动关闭节点缓存，避免污染主配置。
- 需要隔离缓存写回时，使用临时 `XDG_CONFIG_HOME`；具体方法见 [测试文档](testing.md)。
