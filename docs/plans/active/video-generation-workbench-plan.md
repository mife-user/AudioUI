# 专攻视频生成的混合节点与一键成片方案（RM-020）

| 项 | 内容 |
|---|---|
| 版本 | 0.1.0 |
| 状态 | 草案（5 项核心架构方向、v6 契约、Seedance 白名单及 V2 音频/对齐选型已确认；**`V1-1～V1-4` 均已通过用户验收**；`V2-1`、`V2-2` 及 `V3-0` 离屏 WebView2 探针已完成代码、离线门禁与本机实测、**待用户验收**；`V3-1～V4` 尚未实施代码） |
| 最后更新 | 2026-12-12 |
| 适用对象 | 产品、开发、设计 |
| 关联 | [PRD](../../prd.md)（RM-020）、[路线图](../../dev/roadmap.md)、[ADR-032](../../decisions.md#adr-032-混合视频生成工作台多模态生成节点web-帧组件合成与自检闭环草案)、[架构](../../architecture.md)、[Agent 协议](../../agent-protocol.md)、[验收标准](../../acceptance.md)、[AI 视频调研](../../dev/ai-video-workflow-research.md) |

> **范围与历史事实边界**：
> 1. 本文档保留 M0、M1、M2（本地脚本闭环）、U1～U7 / U9 / U10～U25（v5 显式边 DAG、按边版本锁定、箭头重连等；U8 按离线能力核对范围完成、WebSearch 未接入、AC-U-18 未验收）及代码质量专项 Q-0～Q-7（全部已通过用户验收，前置专项出口已完成）的全部既有实现与用户验收事实，**不回改历史验收结论**。
> 2. 本文档所规划的 **`V1` 阶段（`V1-1～V1-4`）均已通过用户验收**（`V1-1`、`V1-2` 于 2026-11-29 验收通过，`V1-3`、`V1-4` 于 2026-12-02 验收通过）；`V2-1`（`audio` 节点领域契约、`audio_bundle@1`/`timing@1` Schema、`MediaKindSubtitle`/`.srt` 双轨存储、纯 Go `edge-tts`、OpenAI 兼容云端 TTS、本地音频/SRT 导入与 `/__audioui__/media` 音频/字幕读取后端闭环）、`V2-2`（`<exe>/tools/whisper/` CLI 探测与本地对齐、OpenAI 兼容云端 ASR、FFmpeg 流式 PCM 静音切分与节拍提取、`RealignAudio` 不可变重对齐、三供应商 DPAPI 凭据及前端 `AudioNode` 试听/逐词时间轴闭环）与 `V3-0`（离屏 WebView2 隔离与逐帧确定性探针 `--probe-renderer`、严格 CSP 与 `X-Wails-Window-Name` 双向隔离、屏外无焦点窗口宿主及 Canvas/`<video>` 双轮乱序一致性实测，见 [V3-0 实测证据](../../dev/evidence/v3-0-webview2-offscreen-probe.md)）**均已完成代码、离线自检与本机实测、待用户验收**；`V3-1`～`V4` **当前均尚未实现代码**。
> 3. 本方案专攻视频生成与工作台内一键直出完整成片 MP4，完全基于 AudioUI 自身 Go + Web + FFmpeg 技术栈从零独立设计，**不引入 3D/游戏引擎，不复用任何外部闭源或专有引擎代码、CLI 命令或协议字段**。

---

## 1. 架构转型诊断与 5 项已确认决策

### 1.1 存量方案瓶颈

| 瓶颈维度 | 原方案现状 | 导致的问题 |
|---|---|---|
| 节点粒度 | `topic → candidate → prompt → agent → script` 五步纯文本串联 | 只产出 JSON 文案时仪式感过重，用户在聊天窗口即可完成相同工作。 |
| 画面表达 | 原 ADR-007 拟采用狭窄私有 `scene_dsl` + Canvas2D | 图层原语受限，既无法充分发挥大模型编写现代动效与排版代码的能力，也难以产出真实感/氛围感镜头。 |
| 交付闭环 | 原 PRD/架构定位“输出分段素材交给剪映精修” | 用户在工作台内无法直接得到完整成片，仍需人工在外部剪辑软件手工对轨拼接。 |

### 1.2 用户已确认的 5 项核心架构决策

| 决策项 | 选定方向 | 核心内容与对存量架构的影响 |
|---|---|---|
| 1. 存量演进策略 | **方案 A：渐进演进** | 保留已验收的 Go `project.json` v5 显式边 DAG、CAS 不可变存储、`pending.txn.json` 崩溃恢复事务、冻结运行快照与 Claude Code CLI + MCP 宿主；弱化冗余纯文本多跳，新增「分镜节点受控一键展开镜头子图」，在现有 DAG 上扩展多模态视听节点。 |
| 2. 可控画面与合成路线 | **路线 1：Web 声明式帧组件 + FFmpeg 合成** | 升级替代原 ADR-007 私有 `scene_dsl` 与原 ADR-003 纯前端 WebCodecs 单一编码路径；采用自研极简帧驱动 React/TS 视频组件运行时（受控离屏视图纯函数逐帧渲染） + 本地 FFmpeg 混流编码管线，配合自研视频质检闭环 MCP 工具让 Agent 自主修错后提交。 |
| 3. 生成式节点分阶段规划 | **分阶段写入方案（`VideoProvider` / `ImageProvider`）** | 建立领域无关的异步媒体生成端口，不经 LLM Agent 中转直接调度云端/本地媒体生成模型并落盘至 CAS；首阶段打通火山方舟 **Seedance**（文生视频、首帧/首尾帧生视频、多参考图角色保持及视频尾帧提取衔接），后续阶段扩展生图节点（如 Seedream）及更多模态与模型适配器。 |
| 4. 配音与时间戳对齐 | **TTS / 本地音频 + 结构化时间轴锚点** | 支持 `edge-tts`、可配置云端 TTS 与本地原声/音乐导入，结合语音识别/强制对齐及可选音乐节拍提取，产出不可变音频产物 + `timing@1`（逐句/逐词起止毫秒、精确音频时长、可选节拍点）及 SRT。 |
| 5. 最终交付形态 | **工作台内直接一键出完整成片 MP4 为主** | 在工作台内对 `video_compose` 节点一键渲染导出完整 1080p H.264 + AAC 成片 MP4；同步保留可选导出 SRT 字幕与分轨素材包作为外部精修兜底，不再强依赖剪映成片。 |

---

## 2. 新节点体系与多模态 DAG 边契约（工程格式 v6 演进草案）

### 2.1 节点角色矩阵

| 节点类型 | 驱动方式 | 核心输入 | 核心输出产物 | 职责说明 |
|---|---|---|---|---|
| `storyboard` | 专用复合节点（内聚指令 + 本地 Claude Code CLI 一次性运行） | 主题描述、参考脚本/文档、可选素材清单 | `storyboard@1`（结构化分镜列表） | 复用 `service/run` 快照锁与 `SubmitRunReply` 待确认追加事务（不破坏既有 `prompt → agent → script` 分离链路）；将创作意图拆解为逐镜旁白、预估时长、画面模式（`seedance_clip` / `motion_graphic` / `hybrid`）、运镜提示词与角色/首尾帧引用；用户确认后可调用 `ExpandStoryboardSubgraph` 一键展开下游镜头节点与连线。 |
| `image` | 零远端费用的确定性媒体处理 | 本地图片导入、或上游 `video_gen` 指定产物版本抽帧 | `image_asset@1` Manifest + 不可变图像二进制 CAS（PNG/JPEG/WebP + 尺寸/缩略图元数据） | 管理首帧、尾帧、角色设定三视图、谱面/截图等静态视觉素材；`mode="extract_frame"` 支持从上游 `video_gen` 产物的尾帧（或指定毫秒帧）提取并固化为不可变图像 CAS，再连入下一镜 `video_gen` 的 `first_frame`/`last_frame`（画布可提供“提取尾帧并接续下一镜”快捷动作，底层调用 Go 命令显式创建 `image` 节点与边）。 |
| `image_gen` | 异步 `ImageProvider`（Go 后端直连，V4 扩展） | `prompt`、`reference_image` | `image_asset@1` Manifest + 不可变图像二进制 CAS | V4 扩展的付费生图节点（如 Seedream 文生图/参考生图），直接产出首尾帧与角色三视图；与 `video_gen` 共享运行前模型/参数确认与“上游更新绝不自动级联重跑”保护。 |
| `audio` | 确定性媒体处理（TTS + 对齐器） | 旁白文本/分镜文案、或本地音频导入（MP3/WAV/FLAC） | `audio_bundle@1` Manifest + 音频二进制 CAS + `timing@1` + `.srt` | 生成配音或导入原声/背景音乐，提取精确 `durationMs`、逐句/逐词起止毫秒时间戳与可选音乐节拍点，作为下游切镜与动效卡点的硬时间基准。 |
| `video_gen` | 异步 `VideoProvider`（Go 后端直连，不走 CLI Agent） | `prompt`、`first_frame`、`last_frame`、`reference_image`、`reference_audio`、`reference_video` | `video_asset@1` Manifest + 视频二进制 CAS（MP4 + `ffprobe` 流信息 + 首尾帧缩略图） | 首批适配火山方舟 Seedance；支持多版本抽卡（每次成功生成追加不可变 Manifest 版本），卡片内嵌播放器预览；需尾帧接续下一镜时，通过下游 `image`（`extract_frame`）节点固化帧图像后再连入。 |
| `video_compose` | 专用复合节点（内聚指令 + 本地 Agent + 自研帧组件运行时 + FFmpeg） | 多路 `video_gen` 片段、`audio`（含 `timing@1`）、`image`/`image_gen`、`storyboard`/`script` | `video_composition@1` Manifest + 合成工程源码 + 成片 MP4 二进制 CAS | 复用 `service/run` 快照锁与 `SubmitRunReply` 事务；Agent 基于 `runtime/video-sdk` 编写帧驱动 TSX 合成组件，经自检 MCP 工具排查排版/静帧/响度问题且无 `blocker` 后提交；用户在工作台内一键渲染合成完整 MP4 成片。 |
| `topic` / `candidate` / `prompt` / `agent` / `script` | 既有 M2/U16 机制 | 既有规则保持不变 | `topics@1` / `script@1` | 保留既有能力与全套回归测试，可作为前期策划或文本上游自由连入 `storyboard`、`video_gen`、`image_gen` 或 `video_compose`。 |

### 2.2 多模态边角色（`edgeRole`）、多槽位唯一键与单版本 Manifest

在 `project.json` v5 的基础上演进为 v6（开发期按既有策略直接演进，不提供旧开发数据迁移）：

1. **通用版本锁定 `sourceVersion`、多模态 `assetVersions` 与单版本 Manifest**：
   - **边字段（已确认，2026-11-28）**：`Edge` 在保留 `id`、`sourceNodeId`、`targetNodeId`、`kind` 的基础上采用 `sourcePort`（默认 `"default"`）、`edgeRole`（默认 `"default"`）与通用 `sourceVersion`（`0` 表示尚未绑定，正整数引用上游节点的不可变产物版本号）。上游重新抽卡或重生成新版本时，已有下游边仍锁定原版本，防止静默破坏已调试好的成片或分镜。
   - **节点产物版本字段（已确认，2026-11-28）**：新增多模态节点（`storyboard`、`image`、`image_gen`、`audio`、`video_gen`、`video_compose`）统一采用通用 `assetVersions`（记录递增版本号 `n`、轻量 JSON Manifest `artifactId` 与关联 `runId`/`taskId`）；既有 `Script` 节点保留 `scriptVersions` 兼容现有脚本链路。
   - **单版本 Manifest 聚合**：当 `audio`、`video_gen`、`image`、`image_gen`、`video_compose` 单次运行产出多份关联文件时，版本号固定绑定到一份轻量 JSON Manifest Artifact（如 `video_asset@1`、`audio_bundle@1`、`image_asset@1`、`video_composition@1`），由 Manifest 聚合引用各二进制媒体 CAS、缩略图、`timing@1` 与 `.srt` 的 `sha256:...` ID。
2. **多槽位边唯一键与 `Connect` / `ReconnectTarget` 扩展**：保持画布「自由连接、禁止成环」的 U14～U16 拓扑原则，并将 v5 的 `(sourceNodeId, targetNodeId)` 单边唯一约束扩展为 `(sourceNodeId, sourcePort, targetNodeId, edgeRole)`（允许同对节点按不同目标槽位建立合法边，既有文本节点沿用 `sourcePort="default"`、`edgeRole="default"`）。`Connect` 与 `ReconnectTarget` 显式携带 `sourcePort` 与 `edgeRole`；多模态节点在前端画布呈现具名槽位输入 Handle。

| `edgeRole` | 典型来源节点 | 目标节点 | 语义与运行时校验规则 |
|---|---|---|---|
| `default` | `topic` / `candidate` / `prompt` / `script` / `storyboard` | 任意 Agent / `storyboard` / `video_gen` / `image_gen` / `video_compose` | 常规上下文或文本提示输入；沿用 U15 输入选择与顺序。 |
| `prompt` | `prompt` / `script` / `storyboard` | `video_gen` / `image_gen` | 作为生成模型的正/负向提示词输入；缺失提示词且无可用动作描述时阻止运行。 |
| `first_frame` | `image` / `image_gen` | `video_gen` | 绑定为生成视频的首帧（若需衔接上一镜尾帧，先经 `image` 节点 `extract_frame` 固化后再连入）；目标节点至多 1 条有效 `first_frame` 输入。 |
| `last_frame` | `image` / `image_gen` | `video_gen` | 绑定为生成视频的尾帧；与 `first_frame` 联用时触发模型兼容校验（如 Seedance 要求 `aspect_ratio=adaptive`）。 |
| `reference_image` | `image` / `image_gen` | `video_gen` / `image_gen` | 允许有序多条，用于角色三视图、画风或场景一致性参考；运行时按所选模型上限校验数量。 |
| `reference_audio` | `audio` | `video_gen` | 作为生成式视频的声音/节奏驱动参考（按模型能力位校验是否支持）。 |
| `reference_video` | `video_gen` / 本地视频产物 | `video_gen` | 用于视频延长或基于参考视频的编辑重绘（V4 高阶能力）。 |
| `timeline_clip` | `video_gen` / `image` / `image_gen` | `video_compose` | 注册为合成节点快照内授权可读的底片视频或图像素材，按有序列表呈现给合成 Agent。 |
| `audio_track` | `audio` | `video_compose` | 注册为合成节点的人声旁白或背景音轨，同时注入其关联的 `timing@1` 时间锚点元数据。 |

### 2.3 分镜受控一键展开（`ExpandStoryboardSubgraph`）

为解决多镜头建图繁琐问题，同时严守「Agent 不可直接调用通用写图工具、所有图拓扑写入必须经由 Go 命令层事务」的不变量：

1. `storyboard` 节点运行结束后，通过 `reply(kind="storyboard")` 提交符合 `storyboard@1` 的结构化分镜清单（先进入预览/待应用状态）。
2. 用户审阅分镜表后点击「展开镜头子图」，前端向 Go 命令层发起 `ExpandStoryboardSubgraph(projectId, storyboardNodeId, options)`。
3. Go 命令层在单次工程事务中按确定性网格避让布局原子创建：每个分镜对应的 `audio` 节点、`image`/`image_gen`（如需首尾帧或设定图）与 `video_gen`（如模式为生成镜头）节点、`video_compose` 汇合节点，以及带有正确 `edgeRole` 的全部有向边。
4. 若事务任一步校验失败（如存在运行锁、布局异常或 ID 冲突），整体回滚不留半成品节点与悬空边。

---

## 3. 三大核心子系统技术方案（纯自研设计）

### 3.1 异步生成模型引擎（`VideoProvider` / `ImageProvider`）

**架构分层**：`domain/port` 定义媒体生成端口与值对象 → `service/mediagen` 负责任务编排、输入快照校验、并发/重试控制与 CAS 落地 → `infra/mediagen/seedance` 实现火山方舟 Ark 异步视频 API 适配。

1. **核心端口契约（草案）**：
   - `Capabilities()`：声明模型能力位（`TextToVideo`、`FirstFrame`、`FirstLastFrame`、`MultiReferenceImages`、`MaxReferenceImages`、`ReferenceAudio`、`ReferenceVideo`、`SupportedAspectRatios`、`SupportedDurations`）。
   - `Submit(ctx, VideoGenRequest) (ProviderTaskHandle, error)`：在启动前校验所有已选边与参数组合（如首尾帧联用时的宽高比要求），按本地读取的 CAS 素材路径准备上传/编码载荷后提交远程任务。
   - `Poll(ctx, providerTaskID) (ProviderTaskStatus, error)`：按退避间隔轮询远端状态，返回 `queued | running | succeeded | failed | canceled` 及成片下载 URI。
   - `Cancel(ctx, providerTaskID) error`：支持用户在任务排队或运行中取消。
2. **异步任务状态机与崩溃恢复**：
   - 远端任务持久化至工程 `media_tasks.json` / `media_tasks/<taskId>.json`：`submitting → queued → running → downloading → verifying → succeeded | failed | canceled`。
   - **重启恢复**：应用启动初始化时扫描未处于终态的 `queued | running | downloading` 记录，允许恢复轮询并下载已产出的云端成片，避免已扣费视频因关闭软件而丢失。
   - **双轨 CAS 存储与强制本地固化**：保留现有 `ArtifactStore`（`payload.json` + `MaxPendingPayloadSize`）承载结构化 JSON 与 Manifest；新增流式 `MediaArtifactStore`（`io.Reader` 流式哈希落盘至 `artifacts/<sha256>/blob.<ext>` + `meta.json`）承载大体积 MP4/WAV/图像，并在 run-scoped MCP `read_artifact` 中硬拒绝直接读取二进制媒体 blob（须改用 `inspect_media_assets`）。云端生成返回的临时链接必须在 `downloading` 阶段立即流式下载并经 `ffprobe` 校验，再生成 `video_asset@1` Manifest 供版本锁定引用，彻底解除外部 URL 过期风险。
3. **凭据与计费防护**：
   - 供应商 API Key 存于独立本地凭据文件 `<exe>/data/secrets.dpapi`，采用 Windows DPAPI（`CryptProtectData`）按当前用户加密落盘（不写 `AppData`，打包拷贝绿色版目录不泄露密钥），纳入 `.gitignore`，**严禁**写入 `project.json`、发送快照、Agent 上下文或应用日志。
   - 启动付费生成节点（`video_gen` 及 V4 `image_gen`）前 UI 明确展示模型名称、时长/分辨率与参数；上游版本更新**绝不自动触发**下游付费生成节点重新执行。

### 3.2 自研声明式 Web 帧组件运行时 + FFmpeg 合成管线

**核心定位**：以标准 Web 渲染能力承载高自由度动态图形、字幕与多素材混排，由本地 FFmpeg 承担高性能视频解码、音频混音与硬件/标准 H.264 成片封装，完全在工作台内一键输出完整 MP4。

1. **自研帧组件运行时（`<exe>/runtime/video-sdk`）与离线 TSX 编译**：
   - 仅保留面向 2D 视频合成与数据可视化的精简纯函数原语（TS strict + React 19）：
     - `useTimeline()`：返回当前帧上下文 `{ frame, fps, width, height, durationInFrames, progress }`。
     - `<Sequence from={number} durationInFrames={number} name={string}>`：声明式片段时间区间容器。
     - `<VideoClip assetId={string} trimStartMs={number} volume={number} fit="cover|contain" />`：引用快照授权的 CAS 视频资产（渲染时映射为可控的确定性画面层，导出时结合 FFmpeg 精准抽帧/混流）。
     - `<AudioClip assetId={string} trimStartMs={number} volume={number} duckingDb={number} />`：音轨声明原语，导出阶段由 FFmpeg 合成多轨音频并执行旁白对背景音乐的自动压低（sidechain ducking）。
     - `<Captions timingAssetId={string} styleVariant={string} maxLines={number} />`：直接消费上游 `audio` 节点生成的 `timing@1` 逐词/逐句时间戳，自动完成卡点高亮与换行。
     - 确定性数学工具：`interpolate()`、`springMotion()`、`seededRandom(seed)`。
   - **绿色版内置编译（零 Node.js 依赖）**：`service/compose` 内嵌纯 Go `esbuild`（`github.com/evanw/esbuild/pkg/api`）离线编译 `steps/<nodeId>/` 下的 `.tsx` 合成组件并解析 `<exe>/runtime/video-sdk`，编译期拦截外部 URL `import` 与越界模块路径，确保在无系统 Node.js / Vite 的干净 Windows 11 环境中开箱即用。
   - **沙箱安全与确定性约束**：合成工程仅在受限离屏 WebView2 视图中以固定 `fps` 和 `seed` 执行；禁用网络外连（CSP `default-src 'none'` + 受控请求拦截）、`Math.random()` 非确定性源与系统凭据访问；资源仅通过受控本地协议读取本次运行快照授权的 CAS 产物（具体能力由前置探针 `V3-0` 实测验证）。
2. **渲染与一键成片导出管线（`service/compose` + `infra/ffmpeg`）**：
   - **绿色版 FFmpeg 目录与权限隔离**：独立子进程二进制置于 `<exe>/tools/ffmpeg/ffmpeg.exe` 与 `ffprobe.exe`（不放在对 Agent 默认开放只读的 `<exe>/runtime/`，也不静态链接进 MIT 协议主 Go 二进制；`RunGuard` 硬拒绝 Agent 读取 `tools/` 与 `data/secrets.*`），同时支持系统 PATH 探测并在 `--self-check` 报告可用状态。
   - **合成策略**：
     - 离屏帧渲染器按 `frame = 0 .. N-1` 步进确定性渲染前景动效/字幕/图文叠层（支持带 Alpha 通道或合成底片），确保视频解码 Seek 同步完成后输出帧序列；
     - FFmpeg 管线根据合成工程导出的音视频时间清单，完成底层 `video_gen` 片段的无损/高精度裁剪、前景叠层合成、多音轨采样率统一与响度均衡（LUFS 规范化），编码输出 `1080p30/60 H.264 (yuv420p) + AAC` 标准 **完整成片 MP4**；
     - 同步支持可选导出 `.srt` 字幕文件及分轨素材包（便于少数需要人工精修的场景）。

### 3.3 自研「视频质检闭环 MCP 工具链」

为解决大模型编写视频合成代码时无法感知实际渲染排版、素材时长缺口与音频响度的问题，为 `video_compose` 节点的运行期 MCP 服务新增 3 个**受快照授权约束的只读/校验工具**（均绑定当前 `runId` / `projectId` / `nodeId`，不授予写图权）：

| MCP 工具名 | 输入参数 | 执行内容与返回值 | 目的 |
|---|---|---|---|
| `inspect_media_assets` | `{ assetIds?: string[] }` | 读取本次运行快照内全部上游媒体产物信息：视频宽高/fps/精确 `durationMs`、音频 `durationMs` 及 `timing@1` 逐句/逐词时间戳摘要（替代 `read_artifact` 读取二进制媒体）。 | 让 Agent 在写第一行合成代码前掌握精确毫秒数据，避免凭空猜测时长。 |
| `verify_video_composition` | `{ entryFile: string, sampleFrames?: number[] }` | 通过 Go 内嵌 `esbuild` 离线编译当前节点 `steps/<nodeId>/` 下的合成工程，执行静态资产引用校验、关键帧 DOM 边界/对比度扫描以及音视频流审计，返回结构化 JSON 诊断报告。 | 在提交产物前自动拦截技术性硬伤，驱动 Agent 自主修正。 |
| `render_diagnostic_frames` | `{ entryFile: string, frames: number[] }` | 按指定帧号列表在受控离屏渲染器快速导出 PNG 截图至当前节点诊断目录，返回逻辑路径供 Agent 视觉审阅。 | 结合多模态模型看图能力，人工交付前自查构图、遮挡与美感。 |

#### 质检错误码体系（AudioUI 独立定义）

| 错误码 | 严重级别 | 检测方法 | 触发条件 |
|---|---|---|---|
| `TEXT_OVERFLOW_OR_CLIPPED` | `blocker` | 离屏 DOM 几何测量（`scrollWidth > clientWidth` / `scrollHeight > clientHeight` / 元素裁剪框越界） | 字幕、标题或卡片正文被截断或溢出容器。 |
| `SAFE_ZONE_VIOLATION` | `blocker` | 离屏 DOM 边界矩形比对画布安全边距（如上下左右 5% 边缘区域） | 关键标题或字幕落入平台遮挡/裁切边缘区。 |
| `LOW_CONTRAST_TEXT` | `warning` / `blocker` | 前景文字计算色与背景采样像素亮度对比度（WCAG AA 阈值校验） | 浅底浅字或深底深字导致文字不可读。 |
| `CLIP_DURATION_UNDERRUN` | `blocker` | 比对 `<Sequence>`/`<VideoClip>` 声明区间与对应 CAS 视频 `durationMs` | 引用 Seedance 短片段时长不足导致尾部意外定格或黑屏。 |
| `TIMING_OUT_OF_BOUNDS` | `blocker` | 比对字幕/片段起止毫秒与音轨及总合成时长 | 字幕时间超出视频总长或时间戳区间倒挂重叠。 |
| `AUDIO_LOUDNESS_ANOMALY` | `warning` / `blocker` | FFmpeg `ebur128` / `volumedetect` 扫描合成音轨 | 音轨静音缺失、峰值削波（> 0 dBTP）或响度严重偏离标准。 |
| `EXTERNAL_NETWORK_FORBIDDEN` | `blocker` | 静态 AST / 沙箱请求拦截检测 | 合成组件代码尝试请求外部网络资源或使用未授权路径。 |

**提交门禁**：Agent 在单次运行内执行「编写代码 → 调用 `verify_video_composition` 与 `render_diagnostic_frames` → 自主修复所有 `blocker` → 调用 `reply(kind="video_composition")`」。服务端 `SubmitRunReply` 在落盘前会再次复验无未解决 `blocker` 且引用的全部资产均在冻结快照授权集合内。

---

## 4. 分阶段实施路线（V1 ～ V4，按依赖与优先级推进）

> **与现有代码质量专项（Q-0～Q-7）的衔接**：Q-0～Q-7 均已验收通过且专项出口已完成；进入对应 `V1` 后端/前端视频模块前的前置整理门禁均已满足，`V1-1` 已具备开工条件。

| 阶段 | 等级 | 目标与核心范围 | 涉及模块与关键交付物 | 出口验证与对应 AC |
|---|---|---|---|---|
| **V1：多模态图 v6 + 媒体 CAS/FFmpeg 底座 + Seedance 节点闭环** | P0 | 打通「图/文输入 → 火山方舟 Seedance 生成 → 本地 CAS 固化 → 经 `image` 抽尾帧接续下一镜」完整可用闭环。 | 1. 工程格式升为 v6（通用 `sourceVersion`、`edgeRole`、`(sourceNodeId, sourcePort, targetNodeId, edgeRole)` 多槽位唯一键、流式 `MediaArtifactStore` 与 Manifest）。<br>2. `infra/ffmpeg` 基于 `<exe>/tools/ffmpeg` 的基础探测与抽帧/流检查封装（`RunGuard` 拒绝访问 `tools/` 与凭据）。<br>3. `domain/port.VideoProvider`、`service/mediagen`、`infra/mediagen/seedance`（文生视频、首帧、首尾帧、多参考图、轮询/取消/重启恢复及 DPAPI 凭据加密）。<br>4. 前端多模态槽位连线、`image` 节点（本地导入 + 视频抽帧）与 `video_gen` 节点（内嵌视频播放器、多版本抽卡切换、费用参数确认）。 | Go 单元/集成/假驱动恢复测试；离线验证不兼容参数拦截；真实授权下完成一次 Seedance 生成与抽尾帧接续；对应 `AC-V-01～04`。 |
| **V2：配音、原声导入与词级时间戳对齐节点闭环** | P0 | 打通旁白配音/本地音频与精确时间轴锚点生产，消除后续合成“盲剪”。 | 1. `audio` 节点模型、`audio_bundle@1` 与 `timing@1` 结构化产物契约。<br>2. `infra/media/edgetts`（及可配置云端 TTS 适配器）与本地音频导入校验。<br>3. `infra/media/aligner`（语音识别/字幕强制对齐产出逐句/逐词毫秒与 SRT，可选节拍提取）。<br>4. 前端 `audio` 节点卡片（音频试听波形/播放、字幕时间轴预览）。 | Go 测试覆盖音频时长与 `timing@1` Schema 校验；生成可用 WAV/MP3 + SRT + 逐词时间戳；对应 `AC-V-05～06`（音频部分）。 |
| **V3：Web 帧组件合成运行时 + 自检 MCP 闭环 + 一键出完整 MP4** | P0 | **核心交付**：替代原路线图 M3 渲染与 M4 导出，在工作台内直接一键输出完整成片 MP4。 | 1. `V3-0` 离屏 WebView2 外网阻断与精确 Seek 截帧技术探针。<br>2. `runtime/video-sdk` 极简帧驱动 React/TS 运行时、Go 内嵌 `esbuild` 离线编译与沙箱加载器。<br>3. `service/compose` 与 MCP 新增 `inspect_media_assets`、`verify_video_composition`、`render_diagnostic_frames` 工具及 `video_composition@1` 提交门禁。<br>4. 离屏逐帧渲染捕获 + FFmpeg 多轨混音（含旁白压低）与 H.264 + AAC 完整 MP4 一键导出（附可选 SRT/素材包导出）；前端 `video_compose` 节点卡片。 | 故意注入溢出/低对比/时长不足/爆音用例验证拦截率；确定性帧对比测试；端到端生成可播放的 1080p H.264+AAC MP4；对应 `AC-V-06～09`。 |
| **V4：分镜一键展开子图 + 生图节点（`image_gen`）与高阶扩展** | P1 | 提升规模化生产效率，补齐前期视觉设定生图与批量调度。 | 1. `storyboard` 节点与 `ExpandStoryboardSubgraph` Go 原子展开命令。<br>2. `ImageProvider` 端口与 `image_gen` 节点（如 Seedream 文生图/参考生图），直接产出首尾帧与角色三视图。<br>3. Seedance `reference_audio` 音画协同与 `reference_video` 延长/编辑扩展。<br>4. 接续 M5 多任务并发队列与 DAG 共享节点删除/回收站策略。 | 原子展开与回滚单测；多镜头协同工作流集成冒烟；对应 `AC-V-04`、`AC-V-10`。 |

### 4.1 逐阶段可执行任务卡拆解（草案）

| 任务卡 | 阶段 | 关联需求 | 前置依赖 | 涉及模块 / 目录 | 核心交付内容 | 对应验收 |
|---|---|---|---|---|---|---|
| `V1-1` | V1 | `F-19` | `Q-4`（已完成） | `internal/domain/entity`、`internal/service/workflow`、`internal/infra/persistence` | 工程格式 v6 多模态图模型（`edgeRole`、`sourceVersion`、`(sourceNodeId, sourcePort, targetNodeId, edgeRole)` 唯一键、`Connect`/`ReconnectTarget` 槽位、新节点类型校验与快照测试）；**已完成（2026-11-29 用户确认验收通过）**（见 [V1-1 自检证据](../../dev/evidence/v1-1-multimodal-graph-v6.md)） | `AC-V-02`、`AC-V-03` |
| `V1-2` | V1 | `F-19` | `V1-1` | `internal/infra/persistence`、`internal/infra/ffmpeg`、`internal/infra/paths`、`internal/app/selfcheck.go` | 流式 `MediaArtifactStore`、`meta.json` 索引、`ArtifactStore`/`ReadRunArtifact` 拒读二进制、`<exe>/tools/ffmpeg` 子进程探测/流检查/抽帧封装、`RunGuard` 拒绝读取 `tools/` 与凭据文件及 `--self-check` 扩展；**已完成（2026-11-29 用户确认验收通过）**（见 [V1-2 自检证据](../../dev/evidence/v1-2-media-cas-ffmpeg.md)） | `AC-V-01`、`AC-V-02` |
| `V1-3` | V1 | `F-19` | `V1-1`、`V1-2` | `internal/domain/{valueobject,entity,port}`、`internal/service/{workflow,mediagen}`、`internal/infra/{secrets,persistence,mediagen/seedance}`、`internal/{handler,app}` | `VideoProvider` 端口、异步任务状态机与重启恢复、火山方舟 Seedance 白名单适配（1.5 Pro/2.0/2.5/2.5 Flash/`ep-*`）、Windows DPAPI 凭据加密（`secrets.dpapi`）、`image_asset@1`/`video_asset@1` Manifest 及 `image` 本地导入/抽尾帧接续后端命令；**已完成（2026-12-02 用户确认验收通过）**（见 [V1-3 自检证据](../../dev/evidence/v1-3-seedance-mediagen.md)） | `AC-V-01～04` |
| `V1-4` | V1 | `F-19` | `Q-5`、`Q-6`（均已完成）、`V1-3` | `frontend/src/{api,stores,hooks,canvas,ui,styles}/`、`internal/{handler,service/mediagen,app}` | 前端多模态具名槽位 Handle 连线/跨槽重连适配、`ImageNode`（本地导入 + 视频抽尾帧）、`VideoGenNode`（内嵌 Range 播放器、多版本抽卡切换、费用参数确认及尾帧接续）、`MediaCredentialPanel` 与 `/__audioui__/media` Range 流；**已完成（2026-12-02 用户确认验收通过）**（见 [V1-4 自检证据](../../dev/evidence/v1-4-multimodal-ui.md)） | `AC-V-01～04` |
| `V2-1` | V2 | `F-20` | `V1-2` | `internal/domain/{valueobject,entity,port}`、`internal/service/media`、`internal/infra/{media/{edgetts,openaitts},secrets,paths,persistence}`、`internal/{handler,app}` | `audio` 节点领域契约、`audio_bundle@1` / `timing@1` Schema、`MediaKindSubtitle`（`blob.srt`）、纯 Go `edge-tts`（原生词/句边界）、OpenAI 兼容云端 TTS（DPAPI 凭据）、本地音频/SRT 导入、FFprobe 校验及 `/__audioui__/media` 音频/SRT 流读取；**代码与离线自检完成，待用户验收**（见 [V2-1 自检证据](../../dev/evidence/v2-1-audio-tts-contract.md)） | `AC-V-05` |
| `V2-2` | V2 | `F-20` | `V2-1` | `internal/infra/{ffmpeg,media/aligner}`、`internal/service/{media,system}`、`internal/{handler,app}`、`frontend/src/{api,canvas,ui,styles}/` | `<exe>/tools/whisper/` CLI 探测与本地对齐、OpenAI 兼容云端 ASR（DPAPI `openai_asr`）、FFmpeg 流式 PCM 静音切分与节拍提取、`RealignAudio` 不可变重对齐、三供应商 DPAPI 凭据与前端 `AudioNode` 试听/逐词时间轴闭环（附单文件原型 `docs/design/v2-2-audio-node-demo.html`）；**代码与离线自检完成，待用户验收**（见 [V2-2 自检证据](../../dev/evidence/v2-2-audio-aligner-ui.md)） | `AC-V-05` |
| `V3-0` | V3 | `F-21` | `V1-2` | `internal/app/`、`internal/infra/renderer/` | **离屏 WebView2 隔离与逐帧确定性技术探针**：`SandboxMiddleware` 双向隔离、`DefaultStrictCSP` 阻断外网、`--probe-renderer` 共享 `WebviewUserDataPath` 屏外无焦点双窗口实测（Canvas 与 `<video>` `direct_url` 双轮乱序 SHA-256 一致，`canaryHits=0`）；**代码与本机 WebView2 实测完成，待用户验收**（见 [V3-0 自检证据](../../dev/evidence/v3-0-webview2-offscreen-probe.md)） | `AC-V-06` |
| `V3-1` | V3 | `F-21` | `V3-0` | `runtime/video-sdk/`、`internal/service/compose`、`internal/infra/renderer/`、`frontend/src/` | 自研极简帧驱动 React/TS 运行时（`useTimeline`、`<Sequence>` 等）、Go 内嵌 `esbuild` 离线 TSX 编译与受控禁外网离屏渲染桥 | `AC-V-06` |
| `V3-2` | V3 | `F-21` | `V3-1`、`V2-2` | `internal/service/compose`、`internal/infra/agent/mcp`、`internal/service/workflow` | `video_compose` 运行期质检闭环 MCP 工具（`inspect_media_assets`、`verify_video_composition`、`render_diagnostic_frames`、`read_artifact` 拒绝二进制）与无 `blocker` 提交门禁 | `AC-V-07`、`AC-V-08` |
| `V3-3` | V3 | `F-21` | `V3-1`、`V3-2` | `internal/service/compose`、`internal/infra/ffmpeg`、`frontend/src/canvas/` | 离屏逐帧捕获 + FFmpeg 多轨混音（含旁白压低）与 1080p H.264+AAC 完整成片 MP4 一键导出及前端 `video_compose` 卡片 | `AC-V-09` |
| `V4-1` | V4 | `F-22` | `V1～V3` | `internal/service/workflow`、`internal/domain/valueobject`、`frontend/src/canvas/` | `storyboard` 分镜节点与 `ExpandStoryboardSubgraph` Go 命令层原子展开镜头子图及布局避让 | `AC-V-10` |
| `V4-2` | V4 | `F-19` | `V1～V3` | `internal/domain/port`、`internal/infra/mediagen/`、`internal/service/run/` | `ImageProvider` 与 `image_gen` 节点（如 Seedream）及 Seedance `reference_audio`/`reference_video` 扩展、M5 并发队列与 DAG 回收站衔接 | `AC-V-04` |

### 4.2 任务级执行门禁（DoR / DoD）

1. **开工前准入（DoR）**：
   - 对应子任务所涉持久化 Schema（如 `project.json` v6、`timing@1`、`video_composition@1`）及关联 ADR 已通过用户评审；
   - 坚持**单任务单分支**推进（`feat/V1-1-...`），禁止在一个提交内跨任务堆叠未评审需求；
   - 测试方案明确：领域单测、假驱动（Fake `VideoProvider` / Fake 浏览器桥）与崩溃恢复测试**先于**真实网络/付费 API 授权测试。
2. **交付前完成定义（DoD）**：
   - 严守分层边界（`domain` 不依赖 `internal` 实现、`service` 只依赖 `domain`、业务真相归属 Go）；
   - Go 与前端离线门禁通过（`go vet . ./internal/...`、`go test . ./internal/...`、`wails3 generate bindings -ts -i -clean=true`、`typecheck`、`lint`、`check:tokens`、定向及全量前端测试、`build`）；
   - 对应证据文档、`CHANGELOG.md`（Unreleased）与路线图状态同步更新，交付用户按 `AC-V-*` 验收。

---

## 5. 风险、安全边界与待评审细则

| 风险 / 待决项 | 边界与控制策略 |
|---|---|
| **云端 API 费用误触发与凭据安全** | 远端 `video_gen`/`image_gen` 节点不参与上游自动级联重跑；运行前弹窗或卡片内明示模型型号、分辨率与时长；限制单次运行并发与显式取消。API Key 使用 Windows DPAPI 加密存放在 `<exe>/data/secrets.dpapi`（不写 `AppData`、不落 `project.json`/日志，纳入 `.gitignore`）。 |
| **生成式代码与工具执行安全** | `video_compose` 产物代码经 Go 内嵌 `esbuild` 编译后仅在禁用网络外连、无本地凭据访问权的受控离屏视图中运行；`RunGuard` 硬拒绝 Agent 访问 `<exe>/tools/` 与 `data/secrets.*`；后端 FFmpeg 仅读取冻结快照授权的 CAS 路径，严格防止路径穿越。 |
| **FFmpeg 分发与许可证** | 通过独立的 `<exe>/tools/ffmpeg/ffmpeg.exe` / `ffprobe.exe` 子进程以 CLI 方式调用，不静态链接进 MIT 协议主 Go 程序，并在随包文档中保留对应声明。 |
| **待用户评审细则（已确认项与 V3 待决项）** | 1. **已确认（2026-11-28）**：工程格式 v6 的 `Edge` 采用 `sourcePort + edgeRole + sourceVersion`（默认 `"default"`）与 `(sourceNodeId, sourcePort, targetNodeId, edgeRole)` 唯一键；新增多模态节点采用通用 `assetVersions`，既有 `Script` 节点保留 `scriptVersions`（`V1-1`、`V1-2` 已于 2026-11-29 验收通过）；<br>2. **已确认（2026-11-29）**：火山方舟 Seedance 模型白名单开放 `doubao-seedance-1-5-pro-251215`（默认）、`doubao-seedance-2-0`、`doubao-seedance-2-5-260628`、`doubao-seedance-2-5-flash` 与 `ep-*` 自定义接入点；默认 `720p`、`5s`（`1.5 Pro`/`2.0` 支持 `4–12s`，`2.5`/`ep-*` 支持 `4–30s` 及 `-1` 自动时长）；纯文生默认 `16:9`，含首/尾帧强制 `adaptive` 且尾帧须配首帧（`V1-3`、`V1-4` 已于 2026-12-02 验收通过）；<br>3. **已确认（2026-12-02）**：`V2` TTS 采用纯 Go `edge-tts`（默认零密钥，含原生词/句边界）+ 本地音频导入 + OpenAI 兼容云端 TTS（DPAPI `openai_tts`）；本地导入音频时间戳对齐采用 `<exe>/tools/whisper/` 独立 CLI 优先 + 可选 OpenAI 兼容云端对齐（DPAPI `openai_asr`）+ `.srt` / 静音切分兜底；产物契约采用 `audio_bundle@1` 聚合音频 CAS + `timing@1` JSON + `blob.srt`；<br>4. **已实测（2026-12-12，待用户验收）**：`V3-0` 探针（`bin/audio-ui.exe --probe-renderer`，WebView2 `158.0.4370.61` + FFmpeg `8.1.1`）实测确认：`Hidden: true` 会触发 Chromium 后台媒体延迟加载使 `<video>` 停留在 `stalled`，改用 `Hidden: false` + 屏外坐标 `(-32000,-32000)` + `WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE` 后 `direct_url` 加载成功、双轮乱序 5 帧 Canvas 与 `<video>` SHA-256 完全一致、`canaryHits=0`、同源越权全 `403`、`webview2/` 严格留在 exe 目录，详见 [V3-0 实测证据](../../dev/evidence/v3-0-webview2-offscreen-probe.md)。 |
