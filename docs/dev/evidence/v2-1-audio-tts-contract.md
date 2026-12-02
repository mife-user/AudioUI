# RM-020 V2-1 自检与音频节点契约 / TTS / 本地导入后端闭环记录

- **任务卡**：`RM-020` `V2-1`（`audio` 节点领域契约、`audio_bundle@1` / `timing@1` Schema、`MediaKindSubtitle` / `blob.srt`、纯 Go `edge-tts`、OpenAI 兼容云端 TTS、本地音频/SRT 导入、`/__audioui__/media` 音频与字幕流读取及 `handler.MediaService` 后端闭环）
- **关联需求与验收**：`F-20`；对应 `AC-V-05` 的 Go 领域、持久化、服务、适配器与 Wails Handler 后端闭环部分
- **状态**：**代码实现与离线自检完成，待用户验收**（`V1-1`、`V1-2` 已于 2026-11-29 验收通过，`V1-3`、`V1-4` 已于 2026-12-02 经用户确认验收通过；本记录为 `V2-1` 离线门禁与受控集成自检证据，不替代用户验收与真实外网 TTS 实测；`V2-2` Whisper CLI / 云端 ASR 对齐器与前端 `AudioNode` 及 `V3～V4` 尚未实现）
- **日期**：2026-12-02

---

## 1. 实现与契约核对摘要

1. **领域值对象、Schema 与端口（`internal/domain/`）**：
   - `internal/domain/valueobject/project.go`：扩展 `OutputKind` 新增 `OutputKindAudioBundle`（`audio_bundle`）与 `OutputKindTiming`（`timing`）；`workflow/pending.go` 的 `SubmitRunReply` 仍显式仅允许 `topics` 与 `script`，Agent 无法越权提交多模态音频产物。
   - `internal/domain/valueobject/media.go`（及 `media_test.go`）：新增 `MediaKindSubtitle`（`subtitle`，扩展名 `.srt`，MIME `application/x-subrip`）及导入上限常量 `MaxImportAudioBytes`（500 MiB）、`MaxImportSubtitleBytes`（2 MiB）。
   - `internal/domain/valueobject/audio.go`、`srt.go`（及 `audio_test.go`）：定义 `TTSProviderEdge`（`edge_tts`，默认）、`TTSProviderOpenAI`（`openai_tts`）、`ASRProviderOpenAI`（`openai_asr`）、8 个内置 Neural 音色目录 `ListEdgeTTSVoices()` 及自定义 `*Neural` 正则校验、`AudioSourceMode`、`AudioOutputFormat`、`AudioAlignMode`、`TimingGranularity`、`TimingAlignSource`、`TimingManifest`（`timing@1`）、`AudioBundleManifest`（`audio_bundle@1`）；实现 `IsDisallowedAudioEndpointIP`（拦截回环/私网/链路本地/CGNAT/未指定等地址）、`ValidateAudioBaseURL`（强制 `https://`，拒绝 userinfo/query/fragment/localhost/私网与回环 IP）、`ValidateAudioNodeParams`（含 TTS 模式下提供商格式与 `openai_tts` 音高/音量边界校验）、`NormalizeAndValidateAudioTTSInput`（含 `openai_tts` 4096 字符上限校验）与纯 Go `FormatSRT`（自动过滤段内空行确保与 `ParseSRT` 往返闭合）/`ParseSRT`/`SplitNarrationSentences`/`BuildProportionalSegments`。
   - `internal/domain/valueobject/structured_payload.go`（及 `structured_payload_test.go`）：接入 `audio_bundle@1` 与 `timing@1` 严格 Schema 校验（校验 `format` 白名单、`segments` 连续索引、单调不减、`0 <= startMs < endMs <= durationMs`、`granularity="word"` 至少含 1 条词边界、`granularity="duration_only"` 无段落、`words` 嵌套区间、`beats` 严格递增且 `strength` 为非负有限数值、`stream.audio` 及 `srtArtifactId` 非空）。
   - `internal/domain/valueobject/environment.go` & `internal/infra/paths/layout.go`（及 `layout_test.go`）：新增 `Layout.WhisperDir`（`<exe>/tools/whisper`，天然受 `RunGuard` 对 `tools/` 的硬拒绝保护，`Ensure` 不自动创建）。
   - `internal/domain/entity/project.go` & `media_task.go`：新增 `AudioNodeParams`（`Node.Clone()` 深拷贝）与 `AudioSynthesisPreview`。
   - `internal/domain/port/media.go` & `port/mediagen.go`：定义 `TTSProvider`、`TTSSynthesisRequest`、`TTSSynthesisResult`、`TTSWordBoundary`、`TTSSentenceBoundary`、`ErrAudioTextEmpty`、`ErrTTSSynthesisFailed`，并在 `CommitAssetVersionInput` 补充 `UpdateAudioParams`。
2. **Workflow、持久化与本地媒体流扩展**：
   - `internal/service/workflow/validate.go` & `internal/infra/persistence/project.go`：在命令层与工程加载/保存校验中接入 `ValidateAudioNodeParams`。
   - `internal/service/workflow/multimodal.go`：`CommitNodeAssetVersion` 支持原子写入 `UpdateAudioParams` 而不改动下游边 `sourceVersion`；`expectedAssetManifestKind` 映射 `NodeTypeAudio -> OutputKindAudioBundle`。
   - `internal/service/mediagen/media_read.go`：扩展 `ResolveNodeVersionMedia` 支持 `OutputKindAudioBundle` 的 `asset=primary`（音频 Range 流）与 `asset=srt`（`blob.srt` 字幕流）。
   - `internal/infra/secrets/store.go`（及 `store_test.go`）：扩展 Windows DPAPI 凭据白名单支持 `seedance`、`openai_tts` 与 `openai_asr` 共存与独立管理。
3. **TTS 适配器与音频编排服务**：
   - `internal/infra/media/edgetts/`（`synthesizer.go`、`synthesizer_test.go`）：基于仓库已有 `github.com/coder/websocket v1.8.14` 实现纯 Go Edge Read Aloud WebSocket 合成器（`Sec-MS-GEC` SHA-256 令牌、SSML 正文与属性 XML 严格防注入转义、超长文本按句分段并结合 48 kbps CBR 物理流时长计入块尾静音偏移、二进制 `Path:audio` 流式落盘及 `WordBoundary`/`SentenceBoundary` 解析），可注入内存 `DialFunc` 全离线回放验证。
   - `internal/infra/media/openaitts/`（`provider.go`、`provider_test.go`）：实现 OpenAI 兼容 `/audio/speech` 适配器，读取 DPAPI `openai_tts` 密钥、支持安全 HTTPS `BaseURL`、禁止 HTTP 自动重定向并通过安全 `DialContext` 阻断 DNS 解析至回环/私网/CGNAT IP（防 SSRF 与凭据降级泄漏）、校验 4096 字符上限与流式上限写入及 HTTP 错误响应密钥脱敏。
   - `internal/service/media/`（`service.go`、`tts.go`、`import.go`、`timing.go`、`service_test.go`）：实现 `ListEdgeTTSVoices`、`PreviewAudioSynthesis`、`SynthesizeAudio`（保留缺失句边界的孤儿词并补充段落、拒绝未适配上游节点原始 JSON 朗读）、`ImportLocalAudio`（严格路径校验 + 拦截 `tools/` 与 `secrets*` + 尊重 `AlignMode` `none`/`srt_only` + 不覆盖 TTS `Format` 配置 + 可选 `.srt` 导入 + FFprobe 校验）、`GetNodeTiming` 与 `Close()` 优雅取消及启动期缓存目录清理，所有版本按 `audio_bundle@1` + 音频 CAS + `timing@1` + `blob.srt` 双轨固化。
   - `internal/handler/media.go`（及 `media_test.go`）与 `internal/app/{media.go,mediagen.go,app.go,media_integration_test.go}`：共享单一 `DPAPISecretStore` 与 `ffmpeg.Inspector` 实例，注册 `handler.MediaService`，合并活动音频任务至 `SetRunActiveCheck` 防止任务期间切换工程，在 `OnShutdown` 调用 `media.Service.Close()`，并补充真实 FFmpeg + DPAPI + `/__audioui__/media` 206 Range 集成测试。

---

## 2. 分层与边界检查

- `internal/domain/` 仅依赖 Go 标准库与域内包，未引入 `internal/service` 或 `internal/infra`。
- `internal/service/media/` 非测试代码仅依赖 Go 标准库与 `internal/domain/*`。
- `internal/handler/media.go` 仅做参数裁剪、必填校验与错误透传，不含业务规则。

---

## 3. 离线自动化门禁、构建与实测结果

全部命令在 `D:\vscode\AI\bilibili\AudioUI` 下以离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）执行：

| 检查项 | 命令与运行方式 | 实测结果 |
|---|---|---|
| Go 格式化与静态检查 | `gofmt -w main.go internal` + `go vet -buildvcs=false . ./internal/...` | 通过（退出码 0） |
| Go 非 MCP 全量测试 | `go test -buildvcs=false -count=1 . ./internal/agenthost ./internal/app ./internal/domain/... ./internal/handler ./internal/infra/agent/claudecli ./internal/infra/audit ./internal/infra/environment ./internal/infra/ffmpeg ./internal/infra/media/... ./internal/infra/mediagen/... ./internal/infra/paths ./internal/infra/persistence ./internal/infra/secrets ./internal/infra/workspace ./internal/service/...`（含真实 FFmpeg 8.1.1 + Windows DPAPI + Range 206 集成闭环 `TestMediaAudioRealFFmpegDPAPIAndRangeStreamEndToEnd`） | 全部 27 个非 MCP 包 `ok`（`port` 无测试文件），退出码 0 |
| Go MCP 包测试 | 沙盒内因禁 `127.0.0.1` 回环监听失败，单条以 `BypassSandbox: true` 运行 `go test -buildvcs=false -count=1 ./internal/infra/agent/mcp` | `ok audio-ui/internal/infra/agent/mcp 0.383s` |
| Wails TS 绑定生成 | 沙盒内执行 `wails3 generate bindings -ts -i -clean=true` | `Processed: 344 Packages, 8 Services, 60 Methods, 19 Enums, 80 Models, 0 Events` |
| 前端静态与令牌检查 | 沙盒内执行 `npm.cmd --prefix frontend run typecheck`、`lint`、`check:tokens` | typecheck 0 errors；lint 0 errors（保留 `usePendingController.tsx` 2 条既有 Fast Refresh 警告）；`token check: ok` |
| 前端全量单元测试 | 沙盒内执行 `npm.cmd --prefix frontend run test -- --configLoader runner` | **34 passed (34)，312 passed (312)** |
| 前端生产构建 | 沙盒内执行 `npm.cmd --prefix frontend run build` | `vite v8.3.5` 通过（`dist/index.html` 0.47 kB、`index-*.css` 86.63 kB、`index-*.js` 665.03 kB） |
| 离线桌面构建 | 沙盒内因 MSYS `tr.exe` 命名对象权限受限失败，单条以 `BypassSandbox: true` 执行 `wails3 build`（`PATH` 含 `GOPATH\bin` 与 `Git\usr\bin`） | 通过，产物 `bin/audio-ui.exe` 已更新 |
| 隔离二进制与自检 | 复制 `bin/audio-ui.exe` 至 `$env:TEMP\audioui-v2-1-check-*` 运行 `--version` 与 `--self-check`（`finally` 彻底清理） | `VERSION_EXIT=0` 输出 `AudioUI v0.2.0`；`SELFCHECK_EXIT=0`，`logs/self-check.json` 含 `ok: true`、`portable: true`、`ffmpeg.installed: true`（8.1.1）、`webview2.installed: true`（158.0.4370.45）、`cli.installed: true`（2.1.332） |

---

## 4. 未覆盖项与待用户验收边界

- **真实外网 TTS 联调**：本次离线自检未访问外网（`edge-tts` WebSocket 与 OpenAI 兼容 `/audio/speech` 分别由内存协议帧回放与 `http.RoundTripper` 替身验证，结合真实本机 FFmpeg 生成的标准 MP3/WAV 完成 `ffprobe`、CAS 固化、DPAPI 凭据与 HTTP `206 Partial Content` Range 流端到端测试）。
- **`V2-2` 留待下一任务卡**：本地 `<exe>/tools/whisper/` 语音识别 CLI 探测、云端 Whisper ASR 强制对齐、FFmpeg 静音切分/可选节拍提取以及前端 `AudioNode` 卡片试听/时间轴界面将在 `V2-2`（含单文件 HTML 交互原型）实现。
