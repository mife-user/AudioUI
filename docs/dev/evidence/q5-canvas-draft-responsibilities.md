# Q-5 前端画布与草稿保存职责拆分自检记录

| 项 | 结果 |
|---|---|
| 状态 | 用户于 2026-11-17 确认验收通过 |
| 关联 | 前后端代码质量专项 Q-5；F-02/F-03/F-05；AC-02、AC-U-02～07、AC-U-19、AC-U-55～65 |
| 范围 | 前端候选查询、画布布局持久化、快照/回执协调、连接关系操作；不改变产品行为、视觉、交互、RPC 或 DTO |

## 实施

- 将 Topic 候选查询与读取状态移至 `useTopicCandidates`；候选结果继续按工程身份及最新 round/artifact 签名隔离，迟到结果不能进入新工程。
- 将拖动防抖、尺寸/位置原子保存、折叠状态、串行队列、失败回滚及模型快照合并移至 `useCanvasNodeLayout`。React Flow 的测量/交互状态仍只在相同工程、节点 ID 和节点类型间保留。
- 将 GraphMutationReceipt 的 revision 协调、成功后快照重试状态移至 `useCanvasMutationSync`；提交成功但读取同步失败时只重试快照，不重复写命令。
- 将普通连线、目标端重连、断开、Script 版本操作、工程切换隔离和关系浮层状态移至 `useCanvasRelations`；现有关系浮层及断开确认呈现移至 `CanvasRelationControls`，调用的仍是原 GraphAPI 命令。
- `PromptParameters` 与 `TopicParameters` 保持独立：两者虽共享防抖、串行保存、IME 与 flush 机制，但 Topic 另有候选数/标题校验、运行及锁定参数重跑，Prompt 有不同任务约束；本任务不抽象共享保存 hook。
- 保持运行前只 flush 所选直接输入中的 Prompt、工程身份与输入锁范围；未发现需要扩大到祖先草稿的后端契约依据。

## 验证

工作目录：`D:\vscode\AI\bilibili\AudioUI`。所有 npm/Go/Wails 操作均使用离线设置；未访问真实 Agent 或网络。

- 重构前定向基线：`WorkspaceCanvas.test.tsx`、`WorkspaceCanvas.realFlow.test.tsx`、`PromptParameters.test.tsx`、`TopicParameters.test.tsx`，4 个文件 / 88 项通过。
- 重构后同一组定向回归：4 个文件 / 88 项通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run typecheck`：通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run lint`：0 错误；保留 `usePendingController.tsx` 既有 2 条 Fast Refresh 警告。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run check:tokens`：通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run test`：25 个文件 / 263 项通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run build`：通过；主 JS gzip 185.96 kB（未压缩 chunk 超过 500 kB 的既有提示仍在）。
- `PATH="$(go env GOPATH)/bin:$PATH" GOPROXY=off GOSUMDB=off npm_config_offline=true wails3 build`：从 `AudioUI/` 目录执行成功；离线 npm 报告依赖已满足，生成绑定、前端生产构建与 Windows exe 均完成。第一次从上级目录执行因找不到 Taskfile 退出，改在项目目录执行后通过。
- `bin/audio-ui.exe --version`：输出 `AudioUI v0.2.0`。
- `git diff --check`：无补丁空白错误。Wails 绑定生成后 Git 对绑定文件报告工作树修改，但绑定文本 diff 为空，未涉及 RPC/DTO 变更。

## 验收记录与未覆盖

- 代码级自检包含自动化测试、类型检查、lint、令牌检查与构建；助手未启动或操控 Wails/浏览器界面。
- 用户于 2026-11-17 确认完成界面验收并通过；具体页面操作步骤和截图未归档。本记录不推断用户未提供的验收细节。
- Q-5 用户验收通过；代码质量专项仍需完成 Q-6a～Q-7，M3 继续等待专项出口。本记录不代表整个专项已完成。
