# RM-020 V3-0 离屏 WebView2 隔离与逐帧确定性技术探针自检与实测记录

- **任务卡**：`RM-020` `V3-0`（离屏 WebView2 隔离与逐帧确定性技术探针：受控会话资产协议与安全策略中间件 `internal/infra/renderer/policy.go`、`--probe-renderer` 诊断命令与 `logs/renderer-probe.json` 报告、共享 `WebviewUserDataPath` 双窗口共存、严格 CSP 外网阻断、同源 Wails 运行时/未授权资产拦截、2D Canvas 与 `<video>` 精确 Seek 双轮乱序逐帧一致性实测）
- **关联需求与验收**：`F-21`；对应 `AC-V-06` 的离屏渲染宿主隔离与逐帧确定性前置验证部分
- **状态**：**代码实现、离线门禁与本机 WebView2 探针实测完成，待用户验收**（`V1-1～V1-4` 已通过用户验收；`V2-1` 与 `V2-2` 已完成代码与离线自检、待用户验收；`V3-0` 已完成代码、门禁与真实 WebView2 实测、待用户验收；`V3-1～V4` 尚未实现）
- **日期**：2026-12-12

---

## 1. 实现与分层核对摘要

1. **受控离屏渲染沙箱策略与探针基础设施（`internal/infra/renderer/`）**：
   - `policy.go`：定义 `OffscreenWindowName`（`"audioui-offscreen-renderer"`）、`RendererHTTPPrefix`（`"/__audioui__/renderer/"`）、`DefaultStrictCSP`（`default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; worker-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'`）；实现 `SessionRegistry`（32 字节随机十六进制令牌、`crypto/subtle.ConstantTimeCompare` 校验、`ValidateAssetID` 防穿越、基于 `paths.IsReparsePoint` 的普通文件与 `AllowedRoots` 祖先重解析点校验）与 `NewSandboxMiddleware` / `ComposeMiddleware`。
   - **双向窗口隔离**：依据 Wails v3 宿主在 `webViewAssetRequest.Header()` 中强制覆写的 `X-Wails-Window-Name`（页面 JS 不可伪造），离屏窗口访问 `/__audioui__/renderer/` 之外的任何路由（含 `/wails/runtime`、`/wails/runtime.js`、`/wails/transport.js`、`/__audioui__/media`、`/`）均被 `403 Forbidden`（`X-AudioUI-Sandbox-Blocked: window-path-denied`）拦截；`"main"` 或其他窗口访问 `/__audioui__/renderer/` 均被 `403 Forbidden`（`non-renderer-window`）拦截；授权资产通过 `http.ServeContent` 提供完整 HTTP `Range` / `206 Partial Content` 支持。
   - `probe_types.go`：定义 `ProbeConfig`、`ProbeReport` 及 Go 侧独立校验器 `EvaluateProbeReport`（核验 Go 本地 canary HTTP 服务器命中为 `0`、中间件窗口及总拦截计数、网络与同源越权 8 项检查、授权资产请求数 `>= 1`、Canvas 与 `<video>` 双轮样本非空/无重复哈希/逐帧 SHA-256 完全一致）。
   - `probe_assets.go`：零内联脚本的 `probe.html` 与自带纯 JS SHA-256 及 `mulberry32` PRNG 的 `probe.js`，覆盖外网阻断（`fetch`、`<img>`、`WebSocket`、`https://example.invalid`）、同源越权阻断（`/wails/runtime`、`/__audioui__/media`、穿越 `assetId`、伪造 `session`）、2D Canvas 320x180 双轮渲染（正序 `[0,7,15,29,45]` vs 乱序 `[45,15,0,29,7]`）及 `<video>` 精确 Seek + `createImageBitmap` 截帧。
   - `probe_video.go` & `hide_window_{windows,other}.go`：调用 `ffmpeg.NewLocator(toolsFFmpegDir)` 定位 FFmpeg，使用 `testsrc2` + `libx264`（`yuv420p`、`-g 30`、`+faststart`）生成 2 秒 30fps 320x180 真实 GOP 测试 MP4。
   - `offscreen_style_{windows,other}.go` & `probe_runner.go`：基于 `Hidden: false` + 屏外坐标 `(-32000, -32000)` + `WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE` 运行离屏渲染窗口，与 `Hidden: true` 的 `"main"` 锚点窗口共享同一 `WebviewUserDataPath`。
2. **应用入口与主 GUI 外层防护（`internal/app/`）**：
   - `startup.go`：新增 `modeProbeRenderer`（`--probe-renderer`）。
   - `probe_renderer.go`：实现 `runRendererProbe` / `runRendererProbeWith`，前置检测 WebView2 运行时，调用 `renderer.RunOffscreenProbe` 并将带版本与环境元数据的完整 JSON 报告原子写入 `logs/renderer-probe.json`。
   - `app.go`：接入 `--probe-renderer` 模式，并在主 GUI `AssetOptions.Middleware` 中通过 `renderer.ComposeMiddleware` 将 `NewSandboxMiddleware` 置于 `NewNodeMediaMiddleware` 外层，保持 `"main"` 窗口既有行为不变。
3. **分层边界检查**：
   - `internal/domain/` 未被修改，不依赖任何 `internal` 实现包。
   - `internal/infra/renderer/` 仅依赖 Go 标准库、`internal/domain/port`、`internal/infra/ffmpeg`、`internal/infra/paths` 及 Wails v3 `application` / `w32`。

---

## 2. 离线门禁与测试结果

全部命令在 `D:\vscode\AI\bilibili\AudioUI` 下以离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）执行：

| 检查项 | 命令与运行方式 | 实测结果 |
|---|---|---|
| Go 格式化与静态检查 | `gofmt -w main.go internal` + `go vet -buildvcs=false . ./internal/...` | 通过（退出码 0） |
| Go 非 MCP 全量测试 | `go test -buildvcs=false -count=1 . ./internal/agenthost ./internal/app ./internal/domain/... ./internal/handler ./internal/infra/agent/claudecli ./internal/infra/audit ./internal/infra/environment ./internal/infra/ffmpeg ./internal/infra/media/... ./internal/infra/mediagen/... ./internal/infra/paths ./internal/infra/persistence ./internal/infra/renderer ./internal/infra/secrets ./internal/infra/workspace ./internal/service/...` | 全部 29 个非 MCP 包 `ok`（`port` 无测试文件；`internal/infra/renderer` 含 `policy_test.go`、`probe_test.go` 与真实 FFmpeg 合成视频测试），退出码 0 |
| Go MCP 包测试 | 单条 `BypassSandbox: true` 运行 `go test -buildvcs=false -count=1 ./internal/infra/agent/mcp`（沙盒禁 loopback） | `ok audio-ui/internal/infra/agent/mcp 0.404s` |
| Wails TS 绑定生成与前端全量门禁 | `wails3 generate bindings -ts -i -clean=true`、`typecheck`、`lint`、`check:tokens`、`vitest run --configLoader runner`、`build` | 绑定生成 `347 Packages, 8 Services, 61 Methods, 19 Enums, 82 Models`；typecheck 0 errors；lint 0 errors（2 条既有 Fast Refresh 警告）；`token check: ok`；**35 passed (35)，317 passed (317)**；`vite v8.3.5` 生产构建通过 |
| 离线桌面构建 | 单条 `BypassSandbox: true` 执行 `wails3 build` | 通过，产物 `bin/audio-ui.exe` 已更新 |

---

## 3. 本机真实 WebView2 探针实测结果与工程结论

将 `bin/audio-ui.exe` 复制至隔离临时目录 `%TEMP%\audioui-v3-0-probe-*` 并以 `Start-Process -Wait` 运行 `--version`、`--self-check` 与 `--probe-renderer`（结束后在 `finally` 中彻底删除临时目录）：

- **版本与自检**：`VERSION_EXIT=0`（`AudioUI v0.2.0`）；`SELFCHECK_EXIT=0`（`webview2.version = 158.0.4370.61`、`ffmpeg.source = path`，`8.1.1-essentials_build-www.gyan.dev`）。
- **探针总结果**：`PROBE_EXIT=0`，`logs/renderer-probe.json` 中 **`ok: true`**，总耗时 `1070ms`；`WEBVIEW2_EXISTS=True`（数据严格落于临时目录 `webview2/`），`APPDATA_AUDIOUI_EXISTS=False`（未写 `%APPDATA%`）。
- **关键工程发现（供 `V3-1` 遵循）**：
  1. **窗口激活策略**：探针初期实测发现，当 Wails v3 窗口设为 `Hidden: true` 时，`w.show()` 与 `w.chromium.Show()` 不会被调用，WebView2 长期保持 `IsVisible=false` 并触发 Chromium 后台媒体延迟加载（`DeferMediaLoad`），导致 `<video>` 停留在 `loadstart(rs=0,ns=2) -> stalled(rs=0,ns=2)`。改用 **`Hidden: false` + 屏外坐标 `(-32000, -32000)` + `WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE`** 后，既不在屏幕可见、不上任务栏/Alt+Tab、不抢焦点，又可立即激活 WebView2 媒体管线。
  2. **授权媒体加载模式**：`videoSeek.loadMode = "direct_url"` 直接通过 `/__audioui__/renderer/asset?session=...&assetId=probe-video` 完成 `<video>` 加载（无需回退 `fetch` + `blob:`）。
  3. **外网与越权拦截**：Go 本地回环 canary 服务器实际命中 **`canaryHits = 0`**；4 项外网请求（`fetch`、`<img>`、`WebSocket`、`https://example.invalid`）全部被 `DefaultStrictCSP` 阻断并记录到 `cspViolations`；同源越权 4 项（`/wails/runtime`、`/__audioui__/media`、穿越 `assetId`、伪造 `session`）全部返回 HTTP `403`（`middlewareWindowBlocked = 2`、`middlewareTotalBlocked = 4`、`assetRequests = 1`）。

### 逐帧确定性实测对比（`320x180 @ 30fps`, `seed=42`, 正序 `[0,7,15,29,45]` vs 乱序 `[45,15,0,29,7]`）

| 帧号 | 2D Canvas Pass1 / Pass2 SHA-256（均一致） | `<video>` 目标时刻 (s) | `<video>` Seek 方法与耗时 (ms) | `<video>` Pass1 / Pass2 SHA-256（均一致） |
|---|---|---|---|---|
| `0` | `5871758dc42c1de8f67827117f1a7d54a6a6d298f0c2959cd546c0b03b723d39` | `0.016667` | `seeked+createImageBitmap` (`2.0` / `1.2`) | `36ef9bb2c109413a86a7f267c20a83fbc6f7eadb37e88badbcc80a32cbc89757` |
| `7` | `580c37c1471ddd2e9772d6fd49a5566627904bdced4e3c1dd6b78fa2cd42979b` | `0.250000` | `seeked+createImageBitmap` (`2.2` / `1.8`) | `f79344998f13e708c573791747c941e49c61b4b9b01a7fd780008d0525aef49f` |
| `15` | `83a3d73f010c6a7bb108d9226908fafcb80f0f27313257674deefbab0753dec9` | `0.516667` | `seeked+createImageBitmap` (`2.9` / `2.6`) | `4a539c5ea86fb6f550ec196345ae7989a7cf651c17d365faa2bdd574cfa0b025` |
| `29` | `c6aa323245a1a8a85dcfa23bc2c1d84bba1c57f8920c3fff5fcfdb585233433f` | `0.983333` | `seeked+createImageBitmap` (`4.0` / `4.2`) | `c70702183f9b7ecb18582ae5e58b636a8a5660cbd70c32fefdf80b3ed14969d7` |
| `45` | `6b49b4d48cb04efe1c010bd487e6417ac78c0029cc77667f5dd8ed7bd1d7679b` | `1.516667` | `seeked+createImageBitmap` (`3.0` / `0.1`) | `4b49d2665a1394abed3061798372a90428890780bccb57476bf2dcf8e820891c` |

- 所有 5 个采样帧在 Canvas 与 `<video>` 两组中均呈现 `nonZeroPixels = 57600`、`uniqueSampleValues = 138..229`、5 个哈希互不相同、正序与乱序两轮逐帧 SHA-256 100% 相等，未出现全黑帧或卡帧。

---

## 4. 未覆盖项与待用户验收边界

- `V3-0` 仅验证隔离与逐帧确定性技术探针，`runtime/video-sdk`、Go 内嵌 `esbuild` 编译、`video_compose` MCP 工具链与一键成片 MP4 导出均留待 `V3-1～V3-3` 实现；`V3-0` 需由用户按标准确认验收。
