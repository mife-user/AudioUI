# RM-020 V2-2 自检与语音强制对齐器、节拍提取及前端 AudioNode 闭环记录

- **任务卡**：`RM-020` `V2-2`（`<exe>/tools/whisper/` 随包 Whisper CLI 探测与离线强制对齐、OpenAI 兼容云端 ASR、FFmpeg 流式静音切分与可选节拍/onset 提取、`RealignAudio` 复用 CAS 不可变重对齐、`WhisperProbe` 接入环境检查与 `--self-check`、前端 `AudioNode` 卡片试听/时间轴/SRT 导出、`MediaCredentialPanel` 三供应商 DPAPI 分页及 `EnvironmentPanel` FFmpeg/Whisper 状态行）
- **关联需求与验收**：`F-20`；对应 `AC-V-05` 的对齐器后端、环境探测与前端 `AudioNode` / 凭据管理闭环部分
- **状态**：**代码实现与离线自检完成，待用户验收**（`V1-1`、`V1-2` 已于 2026-11-29 验收通过，`V1-3`、`V1-4` 已于 2026-12-02 经用户确认验收通过；`V2-1` 与 `V2-2` 均已完成离线门禁与受控集成自检，尚未经用户真机桌面页面与真实外网 TTS/ASR 验收；`V3～V4` 尚未实现）
- **日期**：2026-12-02

---

## 1. 实现与契约核对摘要

1. **领域模型、值对象与端口（`internal/domain/`）**：
   - `internal/domain/valueobject/environment.go`：新增 `WhisperStatus` 值对象并在 `EnvironmentInfo` 增加 `Whisper` 字段。
   - `internal/domain/valueobject/audio.go`（及 `audio_test.go`）：新增 `DefaultOpenAIASRModel = "whisper-1"`、`MaxCloudASRBytes = 25 MiB` 及 `ValidateAudioNodeExtraParams(asrModel, asrBaseURL)`，复用 `ValidateAudioBaseURL` 对云端 ASR 自定义端点执行严格 HTTPS 与防 SSRF 校验。
   - `internal/domain/entity/project.go`：`AudioNodeParams` 新增可选 `ASRModel`、`ASRBaseURL`（`Node.Clone()` 深拷贝），并接入 `internal/service/workflow/validate.go` 与 `internal/infra/persistence/project.go`。
   - `internal/domain/port/environment.go` & `internal/domain/port/media.go`：新增 `WhisperProbe`、`ErrWhisperUnavailable`、`ErrAudioAlignFailed`、`AudioSignalProcessor`、`AudioAlignmentRequest`、`AudioAlignmentResult`、`SpeechAligner`、`AudioSignalAnalysis`、`AudioSignalAnalyzer`，确保 `internal/service/media` 仅依赖 `internal/domain/*`。
2. **FFmpeg 音频信号处理与对齐器适配（`internal/infra/ffmpeg` & `internal/infra/media/aligner`）**：
   - `internal/infra/ffmpeg/audio.go`（及 `audio_test.go`）：为 `*ffmpeg.Inspector` 实现 `TranscodeWAV16kMono`（16kHz 单声道 WAV 转码）与 `StreamMonoPCM16`（8kHz 单声道 PCM16 流式帧读取，避免长音频整段加载入内存）。
   - `internal/infra/media/aligner/`（`whisper_locator.go`、`whisper_probe.go`、`whisper_cli.go`、`cloud_asr.go`、`signal.go`、`hide_window_*.go`、`aligner_test.go`）：
     - `WhisperLocator` / `WhisperProbe`：仅探测 `<exe>/tools/whisper/` 下的受控可执行文件（`whisper-cli.exe` / `main.exe` / `whisper.exe`）与模型文件（`ggml-*.bin` / `*.bin`），不扫描系统 `PATH`，天然受 `RunGuard` 对 `tools/` 的访问边界保护。
     - `WhisperCLIAligner`：隐藏控制台窗口启动本地 Whisper CLI，将输入转码为 16kHz 单声道 WAV，解析 JSON/SRT 词级与句级时间戳并执行严格区间归一化。
     - `CloudASRAligner`：读取 Windows DPAPI `openai_asr` 密钥，校验 25 MiB 上限，禁止 HTTP 自动重定向并通过安全 `DialContext` 阻断回环/私网/链路本地/CGNAT IP 解析，解析 `verbose_json` 词/句时间戳并对错误响应脱敏。
     - `SignalAnalyzer`：流式分析 8kHz 单声道 PCM16 帧提取静音切分语音区间（含按句数量 1:1 孤岛贴合与按语音时长比例映射）及可选能量突变节拍/onset 标记（`TimingBeat`）。
3. **音频编排、环境探测、Handler 与应用组装**：
   - `internal/service/media/`（`align.go`、`service.go`、`import.go`、`tts.go`、`align_test.go`）：
     - 统一 `resolveTimingWithAlignment` 策略：`auto` 默认遵循零外网、零费用降级链（`SRT -> 随包 Whisper CLI -> FFmpeg 静音切分 -> 按字数比例/duration_only`），绝不静默调用收费云端 ASR；`none` 显式保持 `duration_only` 且不生成段落；显式选择 `whisper_cli` / `cloud_asr` 且不可用时返回 `WHISPER_UNAVAILABLE` / `SECRET_NOT_CONFIGURED`。
     - 新增 `RealignAudio`：复用既有版本不可变 CAS 音频产物 `mediaArtifactId`，重跑对齐与可选节拍提取，原子写入新 `timing@1`、`blob.srt` 并追加新不可变 `audio_bundle@1` 版本。
     - 扩展 `cleanStaleAudioTempDirs` 在启动期清理 `.audio-realign-*` 与 `.whisper-align-*` 残留目录。
   - `internal/service/system/service.go`（及 `service_test.go`）、`internal/handler/system.go`、`internal/app/selfcheck.go`（及 `selfcheck_test.go`）：接入 `WithWhisperProbe`、`EnvironmentDTO`（新增 `ToolStatusDTO` 及 `ffmpeg`/`whisper` 状态字段）与 `--self-check` 的 `whisper` 字段（可选工具缺失不阻断 `ok: true`）。
   - `internal/handler/media.go`（及 `media_test.go`）与 `internal/app/{media.go,app.go,media_integration_test.go}`：暴露 `RealignAudio`，装配 `WhisperProbe`、`WhisperCLIAligner`、`CloudASRAligner` 与 `SignalAnalyzer`，新增端到端集成测试 `TestMediaAudioV22SilenceSplitBeatsAndRealignEndToEnd`（真实 FFmpeg 8.1.1 脉冲 WAV -> 静音切分 + 节拍提取 -> 真实 Windows DPAPI `openai_asr` + Cloud ASR 替身 `RealignAudio` -> `/__audioui__/media?asset=srt`）。
4. **交互原型与前端闭环（`docs/design/` & `frontend/src/`）**：
   - `docs/design/v2-2-audio-node-demo.html`：单文件离线 Theme A 交互原型（覆盖 TTS 配音与词级高亮、本地导入与重新对齐、节拍卡点轨道预览、凭据与环境面板）。
   - `frontend/src/api/media.ts`（及 `media.test.ts`）与 `frontend/src/api/mediagen.ts`：封装 `MediaService` Wails 绑定，扩展 `NodeMediaAssetKind` 支持 `'srt'`。
   - `frontend/src/canvas/AudioNode.tsx`、`flowModel.ts`、`CanvasContextMenu.tsx`、`WorkspaceCanvas.tsx`、`frontend/src/styles/workspace.css`：实现音频节点卡片（在线配音 / 本地音频导入切换、`edge_tts` 8 音色与语速/音高/音量、本地音频/SRT 导入、对齐模式与节拍提取开关、`RealignAudio` 复用 CAS 重对齐、`<audio>` Range 播放、确定性语音/节拍时间轨、词级/句级点击跳转时间轴与 `.srt` 字幕下载），注册至画布与两级右键新建菜单，全部样式使用 `tokens.css` 变量。
   - `frontend/src/ui/MediaCredentialPanel.tsx` & `EnvironmentPanel.tsx`：三供应商 DPAPI 凭据切换（`seedance` 默认、`openai_tts`、`openai_asr`），以及环境面板可选工具 `FFmpeg` 与 `Whisper CLI` 状态行。

---

## 2. 分层与边界检查

- `internal/domain/` 仅依赖 Go 标准库与域内包，未引入 `internal/service` 或 `internal/infra`。
- `internal/service/media/` 与 `internal/service/system/` 非测试代码仅依赖 Go 标准库与 `internal/domain/*`。
- `internal/handler/media.go` 与 `internal/handler/system.go` 仅做参数规范化、DTO 映射与错误透传，不含业务规则。
- `frontend/src/` 全部样式遵守 `tokens.css` 令牌规范，未引入硬编码十六进制或 `rgb/rgba` 颜色值。

---

## 3. 离线自动化门禁、构建与实测结果

全部命令在 `D:\vscode\AI\bilibili\AudioUI` 下以离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）执行：

| 检查项 | 命令与运行方式 | 实测结果 |
|---|---|---|
| Go 格式化与静态检查 | `gofmt -w main.go internal` + `go vet -buildvcs=false . ./internal/...` | 通过（退出码 0） |
| Go 非 MCP 全量测试 | `go test -buildvcs=false -count=1 . ./internal/agenthost ./internal/app ./internal/domain/... ./internal/handler ./internal/infra/agent/claudecli ./internal/infra/audit ./internal/infra/environment ./internal/infra/ffmpeg ./internal/infra/media/... ./internal/infra/mediagen/... ./internal/infra/paths ./internal/infra/persistence ./internal/infra/secrets ./internal/infra/workspace ./internal/service/...`（含真实 FFmpeg 8.1.1 + 静音切分 + 节拍提取 + Windows DPAPI `openai_asr` + `RealignAudio` + `/__audioui__/media?asset=srt` 闭环测试） | 全部 28 个非 MCP 包 `ok`（`port` 无测试文件），退出码 0 |
| Go MCP 包测试 | 沙盒内因禁 `127.0.0.1` 回环监听失败，单条以 `BypassSandbox: true` 运行 `go test -buildvcs=false -count=1 ./internal/infra/agent/mcp` | `ok audio-ui/internal/infra/agent/mcp 0.437s` |
| Wails TS 绑定生成 | 沙盒内执行 `wails3 generate bindings -ts -i -clean=true`（并在 `wails3 build` 生产构建中再次校验） | `Processed: 345 Packages, 8 Services, 61 Methods, 19 Enums, 82 Models, 0 Events`（生产构建中 `337 Packages, 8 Services, 61 Methods, 19 Enums, 82 Models, 0 Events`） |
| 前端静态与令牌检查 | 沙盒内执行 `npm.cmd --prefix frontend run typecheck`、`lint`、`check:tokens` | typecheck 0 errors；lint 0 errors（保留 `usePendingController.tsx` 2 条既有 Fast Refresh 警告）；`token check: ok` |
| 前端全量单元测试 | 沙盒内执行 `npm.cmd --prefix frontend run test -- --configLoader runner` | **35 passed (35)，317 passed (317)** |
| 前端生产构建 | 沙盒内执行 `npm.cmd --prefix frontend run build` | `vite v8.3.5` 通过（149 modules，`dist/index.html` 0.47 kB / gzip 0.30 kB、`index-Bo_NOK8Y.css` 89.92 kB / gzip 14.52 kB、`index-DoYiEWb6.js` 703.04 kB / gzip 210.16 kB） |
| 离线桌面构建 | 沙盒内因 MSYS `cat.exe` 命名对象权限受限失败，单条以 `BypassSandbox: true` 执行 `wails3 build`（`PATH` 含 `GOPATH\bin` 与 `Git\usr\bin`） | 通过，产物 `bin/audio-ui.exe` 已更新 |
| 隔离二进制与自检 | 复制 `bin/audio-ui.exe` 至 `$env:TEMP\audioui-v2-2-check-*` 以 `Start-Process -Wait` 运行 `--version` 与 `--self-check`（`finally` 彻底清理） | `VERSION_EXIT=0` 输出 `AudioUI v0.2.0`；`SELFCHECK_EXIT=0`，`logs/self-check.json` 含 `ok: true`、`portable: true`、`cli.installed: true`（2.1.332）、`webview2.installed: true`（158.0.4370.45）、`ffmpeg.installed: true`（8.1.1-essentials_build-www.gyan.dev，source `path`）、`whisper.installed: false`（`WHISPER_UNAVAILABLE: tools/whisper not found`，未阻断启动自检） |

---

## 4. 未覆盖项与待用户验收边界

- **真实桌面 WebView2 界面与交互验收**：本次助手未启动 Wails GUI 窗口或浏览器；前端 `AudioNode` 播放、词级跳转、SRT 下载、`MediaCredentialPanel` 凭据切换及 `EnvironmentPanel` 展示已由 jsdom 单元测试与单文件 HTML 交互原型验证，真实桌面端视觉与播放体验需由用户打开 `bin/audio-ui.exe` 验收。
- **真实外网 TTS / Cloud ASR 与本地 Whisper 模型实测**：离线门禁未访问外网，且本机未放置 `<exe>/tools/whisper/` 二进制与 GGML 模型；`WhisperCLIAligner`、`CloudASRAligner`、`edge-tts` 与 `openai_tts` 的协议、安全拨号、错误脱敏与落盘契约均经可控替身与真实本机 FFmpeg 8.1.1 + Windows DPAPI 端到端闭环验证，真实外网配音/识别与本地 Whisper 模型效果待用户在真机配置凭据或模型后实测验收。
