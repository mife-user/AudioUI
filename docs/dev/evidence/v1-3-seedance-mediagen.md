# RM-020 V1-3 自检与 Seedance 异步视频生成 / 凭据 / 恢复 / Image 后端闭环记录

- **任务卡**：`RM-020` `V1-3`（`VideoProvider` 端口、异步任务状态机与恢复、火山方舟 Seedance 适配、Windows DPAPI 凭据加密、`image_asset@1` / `video_asset@1` Manifest 及 `image` 本地导入/视频抽帧后端命令）
- **关联需求与验收**：`F-19`；对应 `AC-V-01～04` 的 Go 领域、持久化、服务、适配器与 Wails Handler 后端闭环部分
- **状态**：**已完成（2026-12-02 用户确认验收通过）**（本记录为 2026-11-29 完成代码与离线全量门禁、真实 Windows DPAPI 与真实 FFmpeg 集成闭环的自检证据；`V1-1`、`V1-2` 已于 2026-11-29 验收通过，`V1-3` 与 `V1-4` 均已于 2026-12-02 经用户确认验收通过）
- **日期**：2026-11-29

## 1. 实现与契约核对摘要

1. **领域契约与端口（`internal/domain/`）**：
   - `internal/domain/valueobject/id.go`：新增 `MediaTaskIDPrefix = "mt_"` 及 `id_test.go` 校验。
   - `internal/domain/valueobject/project.go` & `structured_payload.go`：扩展 `OutputKind`（`image_asset`、`video_asset`），在 `ValidateStructuredPayload` 中接入 `image_asset@1` 与 `video_asset@1` Manifest Schema 校验；`workflow/pending.go` 的 `SubmitRunReply` 仍显式仅允许 `topics` 与 `script`。
   - `internal/domain/valueobject/mediagen.go`（及 `mediagen_test.go`）：定义 `MediaTaskStatus`（`submitting` / `queued` / `running` / `downloading` / `verifying` / `succeeded` / `failed` / `canceled`）、Seedance 内置模型白名单（`doubao-seedance-1-5-pro-251215` 默认、`doubao-seedance-2-0`、`doubao-seedance-2-5-260628`、`doubao-seedance-2-5-flash`）与 `ep-*` 自定义接入点解析，实现 `NormalizeAndValidateVideoGenInput`（纯文生默认 `720p` + `5s` + `16:9` 且无图像输入拒绝 `adaptive`；含 `first_frame`/`last_frame` 强制 `adaptive`、拒绝单挂 `last_frame`、`1.5 Pro` 禁止首尾帧与 `reference_image` 混用、参考图上限校验、V1 阶段拦截 `reference_audio`/`reference_video`）、`ValidateVideoGenParams`/`ValidateImageNodeParams`、`ImageAssetManifest`、`VideoAssetManifest`、`ProviderCredentialStatus` 与 `MediaTaskEvent`。
   - `internal/domain/entity/project.go` & `media_task.go`：新增 `VideoGenParams`、`ImageNodeParams`（并在 `Node.Clone()` 中深拷贝指针）、`VideoGenSpec`、`MediaTaskSummary`、`MediaTask`、`MediaTasksFile`、`VideoGenPreview`、`AssetVersionDetail` 与 `ChainTailFrameResult`。
   - `internal/domain/port/mediagen.go`：定义 `SecretStore`、`VideoProvider`、`MediaTaskStore`、`MediaTaskStoreProvider`、`MediaDownloader`、`MediaTaskEventPublisher`、`MultimodalWorkflow` 及 `ErrRunningChainLocked` / `ErrVideoTransient` 端口契约（解耦 `mediagen` 与 `workflow`，严守 `service` 只依赖 `domain`）。
2. **Workflow 多模态锁与不可变版本提交（`internal/service/workflow/`）**：
   - `validate.go`：在 `validateParams` 中接入 `ValidateVideoGenParams` 与 `ValidateImageNodeParams`（含模型白名单与能力边界校验）。
   - `multimodal.go`（及 `multimodal_test.go`）：新增 `ReadMultimodalSnapshot`、`BeginMultimodalTask`、`AcquireRecoveredTaskLock`（校验目标多模态节点存在）、`ReleaseTaskLock`、`CommitNodeAssetVersion`（追加 `AssetVersion` 且不修改任何既有下游边 `sourceVersion`）、`CommitExtractedFrameChain`（支持预分配 `ImageNodeID` 与 `generatedNodePosition` 避让布局，原子创建 `image` 节点与可选下一镜 `video_gen` 节点及 `first_frame` 边，强制 `aspectRatio=adaptive`）及 `GetNodeAssetVersion`。
3. **基础设施适配器（`internal/infra/`）**：
   - `internal/infra/secrets/`（`dpapi_windows.go`、`dpapi_other.go`、`store.go`、`store_test.go`）：实现基于 Windows DPAPI（`CryptProtectData` / `CryptUnprotectData` + `CRYPTPROTECT_UI_FORBIDDEN`）的 `DPAPISecretStore`，使用 `AUDPAPI1` 魔数头与原子写盘持久化至 `<exe>/data/secrets.dpapi`（`0o600`），校验非 reparse point、拒绝篡改文件（`SECRET_STORE_CORRUPT`）与非法 Key（`SECRET_INVALID`），状态接口仅暴露尾号脱敏提示。
   - `internal/infra/persistence/media_tasks.go`、`media_tasks_provider.go`、`project.go`（及 `media_tasks_test.go`）：按工程缓存复用 `MediaTaskStore` 实例锁并管理 `media_tasks.json` 索引与 `media_tasks/<taskId>.json` 详情，先写详情再更新索引，严格校验 `InputSnapshot` 一致性，并在加载工程时校验 `VideoGenParams` 与 `ImageNodeParams`。
   - `internal/infra/mediagen/seedance/`（`provider.go`、`downloader.go`、`provider_test.go`）：实现火山方舟 `/contents/generations/tasks` 提交（区分长耗时提交与控制面默认超时、本地图像 CAS Base64 Data URL 编码与 `role` 映射）、状态轮询（标记 `ErrVideoTransient` 可重试瞬时故障）与 `DELETE` 取消，所有 HTTP 错误响应先全量脱敏密钥再按 UTF-8 rune 安全截断；实现仅限 `https://`（支持受控测试客户端）、防无限重定向与 chunked 字节超限实时拦截的流式 `Downloader`。
4. **编排服务、恢复机制与 Wails 暴露（`internal/service/mediagen/`、`internal/handler/`、`internal/app/`）**：
   - `internal/service/mediagen/`（`service.go`、`video_tasks.go`、`recovery.go`、`image_ops.go`、`service_test.go`）：实现 `PreviewVideoGen`、`StartVideoGen`、`CancelVideoTask`（原子取消标记、等待 worker 退出并重载最新快照保护 `ProviderTaskID` 与已提交终态）、`Poll`/下载瞬时故障指数退避重试、`RecoverTasks`、`ResumeProjectTasks` / `TriggerResumeProjectAsync`（节点缺失标为 `RECOVERY_TARGET_MISSING`、瞬时锁冲突延迟重试）、`ImportLocalImage`（在 `<dataDir>/cache/` 暂存并用 `Inspector.Probe` 校验后固化 CAS，对 `EvalSymlinks` 采用 fail-closed 拦截 `tools/` 与 `secrets*`）、`ExtractVideoFrame` 及 `ChainTailFrameToVideoGen`（锁定上游视频节点并将抽取图像 CAS/Manifest 归属到新建 `image` 节点）；`Close()` 仅停止进程内轮询，保留远端在途 `queued`/`running` 状态供重启恢复；缺失凭据时标记 `INTERRUPTED_CREDENTIALS_MISSING` 并保留 `ProviderTaskID`；上游变更不自动触发付费生成重跑。
   - `internal/handler/`（`mediagen.go`、`mediagen_test.go`、`workflow.go`）：暴露 `MediaGenService` 全套绑定方法与 `WorkflowService.GetNodeAssetVersion`；重新生成 Wails TS 绑定（`338 Packages, 7 Services, 55 Methods, 14 Enums, 69 Models`）。
   - `internal/app/`（`eventbus.go`、`mediagen.go`、`app.go`、`mediagen_integration_test.go`）：注册 `MediaGenService`、转发 `"mediagen:task"` 事件、在 `SetRunActiveCheck` 合并活动媒体任务保护、在 `ProjectChanged` 后异步安全触发工程任务恢复（避免死锁 `project.Service.opMu`）、在 `OnShutdown` 优雅退出。

## 2. 分层与边界检查

- `internal/domain/` 仅依赖 Go 标准库与域内包，未引入 `internal/service` 或 `internal/infra`。
- `internal/service/mediagen/` 与 `internal/service/workflow/` 非测试代码仅依赖 `internal/domain/*` 与 Go 标准库（通过 `port.MultimodalWorkflow` 与 `port.Err*` 解耦）。
- `internal/handler/mediagen.go` 仅做参数裁剪、`requireProjectID` 校验与服务转发，不包含业务规则。

## 3. 离线自动化门禁、构建与实测结果

> 所有命令均在 `D:\vscode\AI\bilibili\AudioUI` 下以离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）执行：

| 检查项 | 执行方式与说明 | 结果 |
|---|---|---|
| Go 格式化检查 | `BypassSandbox: true` 下执行 `gofmt -w` 格式化全部新增/修改 Go 文件 | 通过（无残留格式差异） |
| Go 静态检查与非 MCP 全量测试 | 沙盒内执行 `go vet . ./internal/...` 与 `go test -count=1 . ./internal/agenthost ./internal/app ./internal/domain/... ./internal/handler ./internal/infra/agent/claudecli ./internal/infra/audit ./internal/infra/environment ./internal/infra/ffmpeg ./internal/infra/mediagen/... ./internal/infra/paths ./internal/infra/persistence ./internal/infra/secrets ./internal/infra/workspace ./internal/service/...`（含本机 FFmpeg 8.1.1 + 真实 Windows DPAPI + 磁盘 CAS + Fake Seedance 端到端闭环与重启恢复测试 `TestMediaGenRealFFmpegDPAPIAndRecoveryEndToEnd` `3.90s`） | 全部 `ok` 通过 |
| Go MCP 包测试 | 沙盒内因禁止连接 `127.0.0.1` 回环端口失败；以 `BypassSandbox: true` 单独执行 `go test -count=1 ./internal/infra/agent/mcp` | `ok audio-ui/internal/infra/agent/mcp 0.441s` |
| Wails TS 绑定生成 | `BypassSandbox: true` 下执行 `wails3 generate bindings -ts -i -clean=true` | 通过（`338 Packages, 7 Services, 55 Methods, 14 Enums, 69 Models`） |
| 前端静态检查 | 沙盒内执行 `npm.cmd --prefix frontend run typecheck`、`lint`、`check:tokens` | typecheck `0` 错误；lint `0 error`（`2` 条 `usePendingController.tsx` 既有 warning）；`token check: ok` |
| 前端测试与生产构建 | `BypassSandbox: true` 下执行 `npm.cmd --prefix frontend run test` 与 `build` | `31 passed (31)`、`291 passed (291)`；`vite v8.3.5` 产出 `frontend/dist` |
| 离线 Wails 构建 | `BypassSandbox: true` 下补入 `Git\usr\bin` 后离线执行 `wails3 build` | 通过，产出最新 `bin/audio-ui.exe` |
| 隔离 `--version` 与 `--self-check` | 沙盒内在 `$env:TEMP` 新建独立临时 `AUDIOUI_HOME` 目录执行 `.\bin\audio-ui.exe --version`（文件重定向）与 `--self-check`，并在 `finally` 中彻底删除临时目录 | `exit=0` 输出 `AudioUI v0.2.0`；`--self-check` 退出码 `0`，`self-check.json` 含 `ok: true`、`toolsDir` 及 `ffmpeg.installed: true`（`source: "path"`, `version: "8.1.1-essentials_build-www.gyan.dev"`） |

## 4. 未覆盖项与验收边界

- 未实现 `V1-4`（前端多模态具名槽位 Handle UI、`image` 与 `video_gen` 节点卡片及密钥设置面板）、`V2`（音频/时间戳对齐）或 `V3～V4`。
- 未连接真实火山方舟外网付费 API，Seedance 请求/轮询/取消与流式下载由内存 `http.RoundTripper` 协议替身验证。
- 未启动桌面 GUI 窗口，前端未覆盖新增 `MediaGenService` 页面交互。
- 本记录原为 `V1-3` 后端离线全量门禁与受控替身自检证据；用户已于 2026-12-02 确认 `V1-3` 验收通过，上述离线测试边界保留为历史事实记录。
