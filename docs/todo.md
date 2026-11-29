# gg 后续待办

本文件只记录尚未完成的事项；完成状态由 Git 历史回溯。

## 1. 正确性与发布（高优先级）

- [ ] **对齐发布 Go 工具链并补充 CI 验证**
  - `go.mod` 要求 Go 1.27，而 `.github/workflows/release.yml` 仍使用 Go 1.18；发布工作流需要与模块工具链一致，并在构建前执行 `go test ./...` 与 `go vet ./...`。
- [ ] **统一 IPv6 私网地址策略**
  - 当前 `proxy_private=false` 只跳过 IPv4 私网，IPv6 私网仍可能进入代理；需明确预期并补齐实现与测试。
- [ ] **明确信号取消语义**
  - 当前收到信号后 detach 子进程并返回退出码 `1`；需确认是否应转发信号、等待退出或透传退出码，再补充对应测试。
- [ ] **清理 vet 与格式检查基线**
  - 处理 Shadowsocks 自赋值、tracer 的 `reflect.SliceHeader` 警告，以及 `cmd/infra/su.go`、`cmd/subscription_test.go`、`proxy/tcp.go` 的格式问题。

## 2. 订阅与配置（中优先级）

- [ ] **前置地区过滤**
  - 在 Clash 解析阶段先读取节点 `name`，再决定是否调用 `dialer.NewFromClash`，减少无效解析与日志噪声。
- [ ] **补充命令行临时覆盖参数（可选）**
  - 评估增加 `--user-agent`、`--region`、`--region-filter`，便于单次命令覆盖配置文件。
- [ ] **排除关键词 / 节点信息过滤（可选）**
  - 支持过滤 `官网`、`剩余流量`、`到期时间` 等非代理提示节点。

## 3. 测试补齐（中优先级）

- [ ] **覆盖缓存故障转移**
  - 增加主缓存失败、Fallback 成功、全部失败后重拉及同名节点恢复的自动化测试。
- [ ] **补充真实数据面与端到端验证**
  - 覆盖 AnyTLS session/TCP/UoT UDP、Hysteria2 QUIC、VLESS WS/Reality，以及 tracer/ptrace 代理链路；无法自动化的场景应保留可重复的手工步骤。

## 4. 协议与参考项目（按需）

- [ ] **Shadowsocks 插件补充**
  - 评估 `v2ray-plugin` / `shadow-tls` 等插件需求。
- [ ] **核对 `go-graftcp` 历史改动**
  - 私有参考仓库需要本地目录或授权后才能继续比对。
