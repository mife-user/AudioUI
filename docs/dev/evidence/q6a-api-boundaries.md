# Q-6a 前端 API 类型与错误边界自检记录

| 项 | 结果 |
|---|---|
| 状态 | 用户于 2026-11-17 验收通过 |
| 关联 | 前后端代码质量专项 Q-6a；F-01/F-03/F-07；AC-U-35/58 |
| 范围 | Wails 事件边界、错误文本提取、TopicCandidate API 类型；不改变 RPC/DTO、错误契约或界面行为 |

## 实施

- `frontend/src/api/events.ts` 统一解包 Wails `data` 载荷并提供对象边界判断；Workspace 与 Run 订阅只向调用方传递具备必需字段的事件。
- Run 事件校验版本、序号、身份、类型和路径元素；`chainPath: null` 被接受，以匹配 Go 的 nil slice 序列化及无 Topic DAG 运行。
- `frontend/src/api/errors.ts` 统一错误文本提取，保留 `Error`、字符串、带 `message` 对象及其他值的既有显示语义；Pending 与工程切换仍保留原有中文前缀和错误分支。
- `GraphAPI.getTopicCandidates` 改用生成的 `TopicCandidate[]`；U9 fixture 也按生成 DTO 类型声明。宽松候选形状只用于画布测试/开发 fixture。
- 核对本地 `@wailsio/runtime` 3.0.0 的 RPC transport：普通 RPC reject 由 `message` 构造 `Error`，没有独立的稳定 `code` 属性；因此保留 `BUSY`、`PARAMS_CHANGED`、`CONTEXT_CHANGED` 的文本判断。若要改成结构化错误码，需另行评审后端与 Wails 错误契约。

## 验证

工作目录：`D:\vscode\AI\bilibili\AudioUI`。所有 npm 命令均启用离线模式，未访问网络或调用真实 Agent。

- 定向测试：`npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run test -- src/api/errors.test.ts src/api/events.test.ts src/api/runs.test.ts src/api/workspace.test.ts src/ui/ProjectSwitcher.test.tsx src/ui/AgentConsole.test.tsx`：6 个文件 / 49 项通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run typecheck`：通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run test`：29 个文件 / 281 项通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run lint`：0 错误；保留 `usePendingController.tsx` 的 2 条 Fast Refresh 警告。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run check:tokens`：通过。
- `npm_config_offline=true npm --prefix "D:/vscode/AI/bilibili/AudioUI/frontend" run build`：通过；主 JS gzip 186.16 kB，低于 300 kB 目标。Vite 保留既有的单 chunk 未压缩体积超过 500 kB 提示。
- `git diff --check`：代码自检时通过；文档更新后再次复核。

## 未覆盖与边界

- 未启动浏览器、Wails 窗口或真实 Agent；本项没有视觉/交互改动，自动化和生产构建不代表应用页面验收。
- 未改 Go、RPC、DTO 或生成绑定，因此未运行 Go 门禁、绑定生成或 Wails exe 构建。
- 当前工作区原有 9 个生成绑定文件仍标记为修改；本任务未编辑或重新生成这些文件。
- Wails 通用 RPC reject 未提供结构化错误码；当前错误分支行为保持不变，代码码契约待单独评审。
