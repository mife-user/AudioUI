# Q-6b 前端桥接与异步请求协调自检记录

| 项 | 结果 |
|---|---|
| 状态 | 用户于 2026-11-17 验收通过 |
| 关联 | 前后端代码质量专项 Q-6b；F-06/F-07；AC-U-35/38/58 |
| 范围 | 前端异步请求与状态协调；不改 RPC/DTO、持久化格式或视觉设计 |

## 实施

- `App.loadLogs` 通过在途标记共用日志加载请求，避免慢请求期间 5 秒轮询和手动刷新并发；成功或失败后均释放标记。
- 新增 `App.test.tsx`，使用可控延迟响应确认在途请求期间不再发起轮询/手动重复请求，原请求结束后后续轮询可继续。原实现的测试基线在一次慢请求期间发出 3 次查询，确认了重叠。
- 新增 `usePendingController.test.tsx`，覆盖切换待处理项/工程后的迟到详情、`CONTEXT_CHANGED` force 确认，以及应用成功但工程刷新失败后仅重试同步、不重复应用。
- `workspaceBridge`、`workspaceStore`、`runStore` 和 `AgentConsole` 的既有测试已覆盖工程/revision、runId/seq、序号缺口恢复、迟到快照及待处理操作边界，因此保留现有实现与 store 分层。
- Script 已保存版本解析与待确认结果预览采用不同严格度和展示回退规则，本任务未合并解析逻辑。

## 验证

工作目录：`D:\vscode\AI\bilibili\AudioUI`。npm 命令使用离线模式，未联网或调用真实 Agent。

- 定向测试：`npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run test -- src/App.test.tsx src/hooks/usePendingController.test.tsx src/hooks/workspaceBridge.test.ts src/stores/workspaceStore.test.ts src/stores/runStore.test.ts src/ui/AgentConsole.test.tsx --reporter=verbose`：6 个文件 / 56 项通过。
- 前端全量测试：`npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run test`：31 个文件 / 286 项通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run typecheck`：通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run lint`：0 错误；`usePendingController.tsx` 保留 2 条既存 Fast Refresh 警告。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run check:tokens`：通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run build`：通过；主 JS gzip 186.19 kB；保留单个未压缩 chunk 超过 500 kB 的提示。
- Go 门禁、绑定生成和 Wails exe 构建未运行：本任务未改 Go/RPC/DTO；项目 Wails 构建链会清理并重生成 `frontend/bindings`，而工作区已有 9 个绑定文件修改，故为保护既有改动未触发该链。

## 未覆盖与边界

- 未启动浏览器或 Wails 窗口；没有视觉设计变更。用户于 2026-11-17 确认 Q-6b 验收通过，具体页面操作记录未归档。
- Wails exe 未重建，未获得 Wails/WebView2 平台专项测试证据。
- 工作区中原有 9 个绑定文件修改未编辑、未生成、未恢复；本任务不改变其状态。
