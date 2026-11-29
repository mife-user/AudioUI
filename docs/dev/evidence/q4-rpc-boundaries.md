# Q-4 RPC 边界与代码风格自检记录

| 项 | 结果 |
|---|---|
| 状态 | 用户于 2026-11-17 验收通过 |
| 关联 | 前后端代码质量专项 Q-4；F-01/F-03/F-06 |
| 范围 | Workflow handler 工程作用域校验与 RPC 契约核对；不改变 RPC/DTO |

## 实现

- 抽取 `requireProjectID`，统一 Workflow handler 对工程 ID 的去空白与必填校验；原有 `Disconnect`、重连及边版本命令的组合错误提示保持不变。
- 修复 `SelectNode` 未校验空工程 ID 的缺口。缺失或错误的 `projectId` 不再可能以当前活动工程执行选择；拒绝时不修改 active node 或工程 revision。
- 核对 `GraphAPI` 将 `projectId` 透传至绑定，并核对 `ReconnectTarget` 的完整旧边身份、工程作用域及 receipt。RPC/DTO、超时值、稳定错误码和绑定均未改变。
- 未改前端 API：当前工作台调用已传入工程 ID，边界适配是绑定直通；重复事件解包属于后续 Q-6a 范围。

## 验证

工作目录为 `AudioUI/`；Go 与 npm 检查均关闭联网，未调用真实 Agent/CLI。

- 定向 handler：`GOPROXY=off GOSUMDB=off AUDIOUI_LIVE_CLI=0 go -C "D:/vscode/AI/bilibili/AudioUI" test ./internal/handler -run 'TestWorkflowHandler' -count=1`，通过。
- Go 全量：`GOPROXY=off GOSUMDB=off AUDIOUI_LIVE_CLI=0 go -C "D:/vscode/AI/bilibili/AudioUI" test . ./internal/...`，通过。
- Go vet：`GOPROXY=off GOSUMDB=off go -C "D:/vscode/AI/bilibili/AudioUI" vet . ./internal/...`，通过。
- 前端 `typecheck`、`lint`、`check:tokens`、`test`、`build` 均通过；测试为 25 个文件 / 263 项。lint 无错误，有 `usePendingController.tsx` 的 2 条 Fast Refresh 警告。
- 生产构建 JS gzip 为 184.84 kB；构建提示未压缩单个 chunk 大于 500 kB。
- `git diff --check` 无空白错误；Git 提示两个 Go 文件下次写入时 LF 将转换为 CRLF。
- 未生成 Wails bindings：RPC/DTO 未改。未运行 Wails 桌面构建或界面验收；本任务未改变 UI。

## 边界回归

新增 handler 测试覆盖 `SelectNode` 的空白 `projectId` 拒绝、错误工程返回 `PROJECT_CHANGED`、带空格的合法工程 ID 仍可用，以及拒绝请求不改变 active node / revision、成功 receipt 的工程/节点/revision。现有回归继续覆盖重连的完整边身份、旧边冲突、工程隔离与 receipt，以及运行启动稳定错误码。
