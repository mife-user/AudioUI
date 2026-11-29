# RM-020 V1-2 自检与双轨流式媒体 CAS / FFmpeg 底座记录

- **任务卡**：`RM-020` `V1-2`（流式 `MediaArtifactStore`、`meta.json` 索引、`<exe>/tools/ffmpeg` 子进程探测/抽帧封装、`RunGuard` 拒绝 `tools/` 与凭据文件及 `--self-check` 扩展）
- **关联需求与验收**：`F-19`；对应 `AC-V-01`、`AC-V-02` 的媒体持久化、FFmpeg 探测与抽帧及运行隔离底座部分
- **状态**：**按用户指令推进，代码实现与离线自检完成，待用户验收**（自动化检查、真实 FFmpeg 集成单测、离线 exe 构建及 `--self-check` 验证均不替代用户验收；`V1-1` 仍待用户验收，`V1-3`～`V1-4` 及 `V2`～`V4` 尚未实现）
- **日期**：2026-11-29

## 1. 实现与契约核对摘要

1. **领域层值对象、实体与端口（`internal/domain/`）**：
   - `internal/domain/valueobject/media.go`（及 `media_test.go`）：新增 `MediaKind`（`video`/`audio`/`image`）、`MaxMediaArtifactSize`（2 GiB）、`NormalizeMediaExtension`、`ValidateMediaKindExtension`、`DefaultMediaMIMEType`、`MediaStreamInfo`/`VideoStreamInfo`/`AudioStreamInfo`、`FrameExtractMode`（`at_ms`/`last`）与 `FrameImageFormat`（`png`/`jpg`/`webp`）。
   - `internal/domain/valueobject/environment.go`：扩展 `Layout`（`ToolsDir`、`FFmpegDir`、`SecretsFile`）、新增 `FFmpegStatus` 并扩展 `EnvironmentInfo.FFmpeg`。
   - `internal/domain/entity/artifact.go`：新增 `MediaArtifactStorageKind = "media_blob"`、`MediaArtifactMeta` 与 `MediaArtifact`。
   - `internal/domain/port/agent.go`、`environment.go`、`media.go`：新增 `ErrArtifactBinaryNotReadable`、`ErrMediaTooLarge`、`ErrFFmpegUnavailable`、`ErrMediaProbeFailed`、`ErrFrameExtractFailed`、`FFmpegProbe`、`MediaArtifactStore`、`MediaArtifactStoreProvider` 与 `MediaInspector`。
2. **路径布局与安全隔离（`internal/infra/paths/`、`internal/infra/workspace/`、`internal/service/permission/`）**：
   - `internal/infra/paths/layout.go`：`Resolver.Resolve()` 填充 `ToolsDir`（`<root>/tools`）、`FFmpegDir`（`<root>/tools/ffmpeg`）与 `SecretsFile`（`<root>/data/secrets.dpapi`）；`Ensure` 不自动创建 `tools/`。
   - `internal/infra/paths/guard.go`、`run_guard.go`：通过 `isProtectedPathSegment` 与 `rejectProtectedInput`/`rejectProtectedTarget`，在保留共享只读 `<root>/runtime/` 合法访问的前提下，硬拒绝相对路径、父级逃逸、绝对路径及 symlink/junction 访问 `tools/`、`secrets` 与 `secrets.*`。
   - `internal/infra/workspace/view_read.go`、`internal/service/permission/policy.go`：将 `tools`、`secrets`、`secrets.*` 纳入逻辑叠加保留名及 `bashUnsafePathPattern` 硬拒绝规则。
3. **双轨流式 CAS 与二进制直读防护（`internal/infra/persistence/`、`internal/service/workflow/`）**：
   - `internal/infra/persistence/media_artifacts.go`、`media_artifacts_provider.go`：实现流式 `Put`（64 KiB 缓冲写入 + 实时 SHA-256 + 字节上限截断与 staging 清理 + 幂等去重）、`Stat`、`Open`、`ResolveBlobPath`、`Verify`、`Exists` 与 `meta.json` 索引。
   - `internal/infra/persistence/artifacts.go`、`internal/service/workflow/agent_tools.go`、`internal/app/workflow.go`：`ArtifactStore.Get` 识别 `media_blob` 目录并返回 `ErrArtifactBinaryNotReadable`；`workflow.ReadRunArtifact` / `readSnapshotRunArtifact` 先校验快照作用域（未授权仍返回 `CHAIN_SCOPE_DENIED`），授权后遇到媒体产物原样返回 `ARTIFACT_BINARY_NOT_READABLE`。
4. **FFmpeg 探测、流检查、抽帧与 `--self-check`（`internal/infra/ffmpeg/`、`internal/service/system/`、`internal/app/`）**：
   - `internal/infra/ffmpeg/locator.go`：优先探测 `<exe>/tools/ffmpeg/`（半套二进制直接报 `FFMPEG_UNAVAILABLE`，绝不混用），无随包二进制时回退系统 `PATH`（Windows 严格要求 `.exe` 且拒绝 reparse point）。
   - `internal/infra/ffmpeg/probe.go`、`inspector.go`、`hide_window_windows.go`：执行隐藏窗口无控制台子进程校验 `-version`、`ffprobe` 流探测（忽略 `disposition.attached_pic != 0` 的内嵌封面图流），以及 `at_ms`/`last` 原子临时文件抽帧（严格限制 `-protocol_whitelist file`，拒绝 URI 协议、`..`、`-` 开头参数注入与越界时间点）。
   - `internal/service/system/service.go`、`internal/app/selfcheck.go`、`internal/app/app.go`：将 `FFmpegProbe` 接入 `system.Service` 与 `--self-check` 报告（新增 `toolsDir` 与 `ffmpeg` 字段，`report.OK` 仍仅取决于目录与 WebView2 可用性）；未改动 `handler/system.go` 的 `EnvironmentDTO` 与前端 UI。

## 2. 分层与边界检查

- `internal/domain/` 仅依赖 Go 标准库与域内包，未引入 `internal/service` 或 `internal/infra`。
- `internal/service/` 仅依赖 `internal/domain`（测试夹具外）。
- `internal/handler/` 未新增或更改前端 RPC 契约；Wails 绑定与 `V1-1` 一致。

## 3. 离线自动化门禁、构建与实测结果

> 所有命令均在 `D:\vscode\AI\bilibili\AudioUI` 下以离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）执行：

| 检查项 | 执行方式与说明 | 结果 |
|---|---|---|
| Go 格式化检查 | `BypassSandbox: true` 下格式化全部新增/修改 Go 文件后，`gofmt -l` 对新增包与文件检查 | 无差异输出 |
| Go 静态检查与非 MCP 全量测试 | 沙盒内执行 `go vet . ./internal/...` 与 `go test -count=1 . ./internal/agenthost ./internal/app ./internal/domain/... ./internal/handler ./internal/infra/agent/claudecli ./internal/infra/audit ./internal/infra/environment ./internal/infra/ffmpeg ./internal/infra/paths ./internal/infra/persistence ./internal/infra/workspace ./internal/service/...`（含本机 FFmpeg 8.1.1 生成 MP4 → `Put` → `Probe` → `ExtractFrame` → `Put` → `Verify` 真实闭环测试） | 全部 `ok` 通过 |
| `ffmpeg` 补丁后回归 | 补充 `attached_pic` 过滤与测试后，沙盒内执行 `go vet ./internal/infra/ffmpeg` 与 `go test -count=1 ./internal/infra/ffmpeg` | `ok audio-ui/internal/infra/ffmpeg 1.962s` |
| Go MCP 包测试 | 沙盒内因禁止连接 `127.0.0.1` 回环端口失败；按计划以 `BypassSandbox: true` 执行 `go test -count=1 ./internal/infra/agent/mcp` | `ok audio-ui/internal/infra/agent/mcp 0.512s` |
| Wails TS 绑定生成 | 沙盒内因 `frontend/.bindings-tmp-*` 目录创建报 `Access is denied`；在 `BypassSandbox: true` 下执行 `wails3 generate bindings -ts -i -clean=true` | 通过（335 Packages, 6 Services, 41 Methods, 8 Enums, 49 Models） |
| 前端静态检查 | 沙盒内执行 `npm.cmd --prefix frontend run typecheck`、`lint`、`check:tokens` | typecheck 0 错误；lint 0 error（2 条既有 warning）；`token check: ok` |
| 前端测试与生产构建 | 沙盒内因写入 `frontend/node_modules/.vite-temp/` 两次报 `EPERM`；在 `BypassSandbox: true` 下执行 `npm.cmd --prefix frontend run test` 与 `build` | `31 passed (31)`、`287 passed (287)`；`vite v8.3.5` 构建 `frontend/dist` 通过 |
| 离线 Wails 构建 | 沙盒内因 MSYS2 `cat.exe` `NtCreateDirectoryObject` 拒绝与 `.bindings-tmp` 权限限制切为 `BypassSandbox: true`，补入 `Git\usr\bin` 后离线执行 `wails3 build` | 通过，产出最新 `bin/audio-ui.exe` |
| 隔离 `--version` 与 `--self-check` | 沙盒内在 `$env:TEMP` 下新建临时 `AUDIOUI_HOME` 目录执行 `.\bin\audio-ui.exe --version` 与 `--self-check`，并在 `finally` 中彻底删除临时目录 | 两者均退出码 `0`；输出 `AudioUI v0.2.0`，`self-check.json` 含 `ok: true`、`toolsDir` 与 `ffmpeg`（`installed: true`, `source: "path"`, `version: "8.1.1-essentials_build-www.gyan.dev"`） |
| 版本一致性与最终全量 Go 回归 | 沙盒内执行 `go vet . ./internal/...` 与 `go test -count=1 .` 及全部非 MCP Go 包回归（验证 `version_test.go` 与 `CHANGELOG.md` 一致性） | 全部 `ok` 通过（`audio-ui` `0.197s`） |

## 4. 未覆盖项与验收边界

- 未实现 `V1-3`（`VideoProvider` / Seedance / `secrets.dpapi` 读写）、`V1-4`（多模态节点卡片与槽位 UI）或 `V2～V4`。
- 本机通过 `PATH` 中的 FFmpeg 8.1.1 执行了真实媒体集成单测与 `--self-check`；`<exe>/tools/ffmpeg/` 随包优先及半套错误目前仅由单测桩文件覆盖。
- 未启动桌面 GUI 窗口、未启动真实 Claude CLI / Agent 会话、未连接外网或外部模型 API。
- 本记录仅证明代码实现与离线门禁自检通过，**不替代用户对 `V1-1` 与 `V1-2` 的评审与验收**。

## 5. PR 代码审查加固修复补充

根据 PR 代码审查意见已完成以下专项加固修复（最终仍待用户按对应 `AC-V-01`、`AC-V-02` 验收）：

- **Bash 引号、NTFS 尾点与 ADS 隔离加固**：完善 `RunGuard` 与权限策略对 Bash 引号路径、Windows NTFS 尾部点号/空格规避及备用数据流（ADS `:`）访问 `tools/` 与 `secrets*` 的拦截。
- **系统 `PATH` 符号链接与 `CREATE_NO_WINDOW` 修复**：加固系统 `PATH` 中 `ffmpeg`/`ffprobe` 符号链接与祖先目录 reparse point 检查，并修正 Windows 子进程隐藏控制台创建标志（`CREATE_NO_WINDOW`）。
- **`MediaArtifactStore` 跨模态去重检查**：在流式 `Put` 幂等去重路径校验既有条目的 `MediaKind` 与扩展名一致性，防止同哈希跨模态写入静默冲突。
