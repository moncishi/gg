# gg 文档索引

每份文档只维护自己权威范围内的信息；其他文档使用链接引用。详细角色与更新策略以 [sort-out.config.txt](../sort-out.config.txt) 为准。

## 必备文档

| 文档 | 作用与权威范围 | 更新时机 |
| --- | --- | --- |
| [AGENTS.md](../AGENTS.md) | Agent 工作说明、硬约束与当前验证基线；不记项目历史 | 每次运行 |
| [architecture.md](architecture.md) | 架构、模块职责、数据流与当前协议支持矩阵 | 相关变更时 |
| [testing.md](testing.md) | 测试命令、写法、环境要求、覆盖边界与 CI 约定 | 相关变更时 |

## 用户与操作文档

| 文档 | 作用与权威范围 | 更新时机 |
| --- | --- | --- |
| [README_zh.md](../README_zh.md) | 中文用户入口，双语 README 的权威源 | 相关变更时 |
| [README.md](../README.md) | 英文用户入口，功能语义与中文 README 同步 | 相关变更时 |
| [ai-guide.md](ai-guide.md) | AI Agent 非交互配置、运行与排障手册 | 相关变更时 |
| [business-logic.md](business-logic.md) | 配置语义、订阅解析、节点选择、缓存与生命周期契约 | 相关变更时 |
| [subscription-and-protocol-notes.md](subscription-and-protocol-notes.md) | 长期有效的协议兼容性限制与订阅排障经验 | 手动 |
| [todo.md](todo.md) | 当前未完成待办，不保留已完成历史 | 每次运行 |

## 维护规则

- 文档全部入库；密钥、真实订阅、节点密码等凭据值绝不入库。
- 当前支持矩阵只在架构文档维护，README 保留摘要和指针。
- 配置与业务流程只在业务逻辑文档详细维护，操作手册保留命令和排障步骤。
- 状态、进度和验证结果放在 `AGENTS.md` 或待办中，不写入稳定的架构/测试文档。
- 文档增删、移动或作用变化时，同步更新本索引与 `sort-out.config.txt`。
