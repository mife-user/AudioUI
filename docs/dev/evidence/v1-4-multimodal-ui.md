# RM-020 V1-4 自检与离线构建证据（前端多模态 UI 与本地媒体预览闭环）

- 日期：2026-11-30
- 对应任务卡：`RM-020 / V1-4`（`F-19`、`AC-V-01～04` 前端多模态交互闭环，前接已验收的 `V1-1`/`V1-2`/`V1-3`）
- 结论：**已完成（2026-12-02 用户确认验收通过）**（2026-11-30 完成代码实现、绑定重生成、全量自动化单测与离线 Wails 构建/隔离自检；下方离线测试未覆盖项保留为客观历史记录）。

---

## 1. 核心交付范围

1. **交互原型与前端设计稿**：
   - `docs/design/v1-4-multimodal-video-demo.html`：单文件离线 HTML 交互原型（覆盖槽位连线与折叠态 Handle、VideoGen 参数与 Seedance 比例锁定、费用参数弹窗与 DPAPI 凭据、本地 Range 视频播放器与抽尾帧接续 4 个视图）。
   - `docs/frontend-design.md`：更新 `0.2.18 草案`、新增 `4.12` 节并同步组件索引表。
2. **授权隔离的本地 CAS 媒体 HTTP 流端点**：
   - 新增 `port.MultimodalWorkflow.GetNodeAssetVersion`、`mediagen.Service.ResolveNodeVersionMedia`（严格校验 `projectId`、`nodeId`、不可变版本与 Manifest 归属）、`handler.NewNodeMediaMiddleware`（`/__audioui__/media`，使用 `http.ServeContent` 原生支持 HTTP `Range` / `206 Partial Content` 与 `nosniff`），并在 `internal/app/app.go` Wails `AssetOptions.Middleware` 中挂载。
3. **前端 API、任务状态 Store 与事件桥接**：
   - `frontend/src/api/mediagen.ts`：`MediaGenAPI`、`FALLBACK_SEEDANCE_MODELS`、`"mediagen:task"` 事件解码与订阅、`Dialogs.OpenFile` 本地图像选择、CAS 媒体 URL 构造。
   - `frontend/src/canvas/graphApi.ts`：补充 `getNodeAssetVersion`。
   - `frontend/src/stores/mediaTaskStore.ts`：活跃/终态状态管理与防乱序覆盖保护；`frontend/src/hooks/workspaceBridge.ts` 接入初始 `listMediaTasks` 同步、`"mediagen:task"` 实时监听与终态刷新工程快照；`frontend/src/App.tsx` 将活跃媒体任务纳入顶栏忙碌态与工程切换阻断（`isBusy`）。
4. **具名槽位连线、箭头跨槽重连与多模态版本管理**：
   - `frontend/src/canvas/flowModel.ts` / `edgeRouting.ts` / `CanvasEdge.tsx` / `useCanvasRelations.ts`：为 `video_gen` 挂载 `video_gen-input`、`video_gen-slot-prompt`、`video_gen-slot-first_frame`、`video_gen-slot-last_frame`、`video_gen-slot-reference_image` 5 个常驻左侧 Handle（折叠态保持可用位置），支持按 `targetHandleId` 分组重连错位（`reconnectSlot`）、同节点跨槽拖拽改接与回归通用口时显式置回 `edgeRole: "default"`。
   - `frontend/src/canvas/CanvasRelationControls.tsx`：多模态来源边支持在连接浮层内通过 `SetEdgeSourceVersion` 切换固定版本（保留 `已固定版本 v{N}` 文本）。
   - `frontend/src/canvas/CanvasContextMenu.tsx`：在 `脚本` 后追加 `图像` 与 `视频生成` 节点创建入口，保持原有键盘顺序兼容。
5. **多模态节点卡片与凭据面板**：
   - `frontend/src/canvas/ImageNode.tsx`：本地图片浏览导入、上游 `video_gen` `last`/`at_ms` 抽帧（PNG/JPG/WebP）、CAS `<img>` 懒加载预览与多版本切换。
   - `frontend/src/canvas/VideoGenNode.tsx`：Seedance 4 个内置模型 + `ep-*` 接入点参数配置（首/尾帧连线锁定 `adaptive`）、提示词草稿防抖保存与生成前上游 Prompt/草稿协同 flush、`PreviewVideoGen` 费用参数/槽位/凭据门禁弹窗（支持就地 DPAPI 保存 Key）、`StartVideoGen` / `CancelVideoTask`、CAS Range `<video>` 播放器（带首帧封面）、纯预览抽卡切换与 `ChainTailFrameToVideoGen` 尾帧接续。
   - `frontend/src/ui/MediaCredentialPanel.tsx` & `SystemDrawer.tsx`：提供火山方舟 Seedance API Key 的本地 DPAPI 加密保存、脱敏状态展示与清除。
   - `frontend/src/styles/workspace.css` & `agent.css`：全部遵循 `tokens.css` CSS 变量。

---

## 2. 离线验证与构建命令实录

全部验证在离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）下于 `D:\vscode\AI\bilibili\AudioUI` 执行：

| 检查项 | 命令与运行方式 | 实测结果 |
|---|---|---|
| Go 格式化 | `gofmt -w`（本次新增/修改的 6 个 Go 文件） | 通过（退出码 0） |
| Go 静态检查 | `go vet -buildvcs=false . ./internal/...` | 通过（退出码 0） |
| Go 非 MCP 全部测试 | `go test -buildvcs=false -count=1 . ./internal/agenthost ... ./internal/service/workflow`（全部 25 个非 MCP 包，其中 `port` 与 `winmsg` 无测试文件） | 全部 `ok`（退出码 0；覆盖 `media_read_test.go`、`media_http_test.go`、`app`、`workflow`、`mediagen`、`seedance` 等） |
| Go MCP 包测试 | `go test -buildvcs=false -count=1 ./internal/infra/agent/mcp`（Windows 沙箱禁 loopback `127.0.0.1`，单条提权运行） | `ok audio-ui/internal/infra/agent/mcp 0.441s` |
| Wails TS 绑定生成 | `wails3 generate bindings -ts -i -clean=true`（Windows 沙箱禁创建临时目录，单条提权运行） | `Processed: 338 Packages, 7 Services, 55 Methods, 14 Enums, 69 Models, 0 Events` |
| 前端类型检查 | `npm.cmd --prefix frontend run typecheck` | `tsc --noEmit` 通过（0 errors） |
| 前端代码规范 | `npm.cmd --prefix frontend run lint` | `eslint .` 通过（0 errors，保留 `usePendingController.tsx` 2 条既有 Fast Refresh 警告） |
| 设计令牌校验 | `npm.cmd --prefix frontend run check:tokens` | `token check: ok` |
| 前端全量单元测试 | `npm.cmd --prefix frontend run test`（Vitest，Windows 沙箱写 `.vite-temp` 报 `EPERM`，可使用 `--configLoader runner` 或单条提权运行） | **34 个测试文件全部通过，312 项测试通过**（含新增/更新 `mediagen.test.ts` 9 项、`mediaTaskStore.test.ts` 2 项、`workspaceBridge.test.ts` 16 项、`flowModel.test.ts` 20 项、`WorkspaceCanvas.test.tsx` 23 项、`WorkspaceCanvas.realFlow.test.tsx` 49 项、`MultimodalNodes.test.tsx` 7 项） |
| 前端生产构建 | `npm.cmd --prefix frontend run build` | `vite build --mode production` 通过（`dist/index.html` 0.47 kB、`index-*.css` 85.53 kB、`index-*.js` 660.45 kB） |
| 离线桌面构建 | `wails3 build`（`PATH` 含 `C:\Program Files\Git\usr\bin`；MSYS 工具在沙箱受限，单条提权执行） | 通过，产物 `bin/audio-ui.exe` 生成 |
| 隔离二进制与自检 | 复制 `bin/audio-ui.exe` 至 `%TEMP%\audioui-v1-4-check-*` 运行 `--version` 与 `--self-check`（完成后清理） | `--version` 输出 `AudioUI v0.2.0`；`--self-check` 退出码 0，生成 `logs/self-check.json`（`ok: true`、`portable: true`、`ffmpeg.installed: true` 8.1.1、`webview2.installed: true` 158.0.4370.45、`cli.installed: true` 2.1.332） |

---

## 3. 未覆盖项与待用户验收边界

- **真实桌面 WebView2 窗口手工交互**：Vitest + jsdom/React Flow 测试已覆盖节点 DOM、Handle 布局与连线/弹窗逻辑，但真实桌面窗口内拖拽跨槽重连手感、`<video>` 硬件解码拖动进度条（Range Seek）以及原生 `Dialogs.OpenFile` 文件选择框需用户在构建后的绿色版中实地验证。
- **真实远端付费生视频与尾帧接续端到端联网**：本次自检严守不未经授权下载外网或消耗远端计费额度，真实火山方舟 Ark API Key 填写、`PreviewVideoGen -> StartVideoGen -> 下载固化 -> Range 播放 -> ChainTailFrameToVideoGen` 全链路需用户手工验收 `V1-3` + `V1-4` 时实测确认。
