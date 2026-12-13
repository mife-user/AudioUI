# 架构设计

> 本文面向开发。产品概念与流程见 [product.md](product.md)；Agent 细节见 [agent-protocol.md](agent-protocol.md)。

> **U21～U24 状态**：U21 底部链路收纳、U22 工程作用域目标端原子重连、U23 箭头拖拽与关系浮层均已通过用户验收。U24 已移除旧来源替换 API/实现及顶部连接入口和自动输入关系栏；Go/前端全量测试、类型检查、lint、令牌检查及离线 Wails 构建通过，用户于 2026-11-15 确认 AC-U-63～65 页面验收通过。当前普通新增边只新增输入，已有边只通过目标端重连改接；断开及 Script 固定版本由线身浮层提供，不迁移工作区。

## RM-020 混合视频生成与一键成片目标架构（草案，V1 已验收，V2-1/V2-2 待验收）

> **状态**：草案（用户已确认 5 项核心架构方向、v6 持久化字段契约、Seedance 模型白名单及 `V2` 音频/对齐选型；**`V1` 阶段 `V1-1～V1-4` 均已通过用户验收**（分别见 [V1-1](dev/evidence/v1-1-multimodal-graph-v6.md)、[V1-2](dev/evidence/v1-2-media-cas-ffmpeg.md)、[V1-3](dev/evidence/v1-3-seedance-mediagen.md)、[V1-4](dev/evidence/v1-4-multimodal-ui.md)）；`V2-1` 音频契约与 TTS/本地导入后端闭环（见 [V2-1 自检证据](dev/evidence/v2-1-audio-tts-contract.md)）、`V2-2` 语音强制对齐器、节拍提取与前端 `AudioNode` 闭环（见 [V2-2 自检证据](dev/evidence/v2-2-audio-aligner-ui.md)）及 `V3-0` 离屏 WebView2 隔离与逐帧确定性探针（`internal/infra/renderer` + `--probe-renderer`，见 [V3-0 实测证据](dev/evidence/v3-0-webview2-offscreen-probe.md)）均已完成代码、离线自检与本机实测、**待用户验收**）。`V3-1～V4` 合成/分镜模块尚未实现，详细设计见[混合视频生成工作台方案](plans/active/video-generation-workbench-plan.md)与 [ADR-032](decisions.md#adr-032-混合视频生成工作台多模态生成节点web-帧组件合成与自检闭环草案)。

```text
presentation  React 画布（新增 image / image_gen / audio / video_gen / video_compose / storyboard 节点视图）
              + 受控离屏帧渲染视图（加载 <exe>/runtime/video-sdk）
      ↓
handler       project / workflow / run / mediagen / compose / media
      ↓
service       workflow（v6 edgeRole + sourceVersion + 多槽位唯一键 + ExpandStoryboardSubgraph）
              mediagen（异步媒体任务状态机、重启恢复、流式 MediaArtifactStore 固化）
              compose（Go 内嵌 esbuild 离线编译 TSX、自检报告复验、一键导出 MP4 编排）
      ↓
domain        新增 VideoProvider / ImageProvider / AudioAligner / ComposeVerifier 端口
      ↑
infra         mediagen/seedance（火山方舟 Ark 异步视频适配 + DPAPI 凭据）
              ffmpeg（<exe>/tools/ffmpeg 独立子进程 ffmpeg/ffprobe 抽帧、ebur128 响度审计、混流与 H.264 编码）
              media/{edgetts,openaitts,aligner} · agent/mcp（扩展只读质检工具、read_artifact 拒读二进制）
```

## U15/U16 多上游无环图运行与版本引用（U15、U16 已验收）

用户已确认各阶段可按任意创建顺序有方向地连接、允许多个上游但禁止成环；U14 显式边及单路径过渡已于 2026-11-12 通过用户验收。U15 无 Topic/DAG 运行、v3 快照、输入选择与工作区隔离已完成实现、自检并通过用户界面验收。U16 工程格式 v5 的 Script 来源边版本、Agent v4 运行快照与输出目标冻结、Topic 重跑独立候选批次均已按设计实现，并于 2026-11-14 通过用户验收。技术范围见 [ADR-030](decisions.md#adr-030-多上游无环图与版本引用草案)。

U15 保留旧有效 Topic 单路径的 v2 快照；无 Topic 或 DAG 汇合使用 v3 输入快照，冻结选中边、顺序/角色、必要祖先子图、产物版本和输出绑定。U16 的 v4 快照按来源边冻结 Script 版本与 artifact，并将输出目标（既有 Script 或预留的新 Script ID）固定到运行；已有结果确认后追加，显式并行目标仅在合法结果提交事务中创建。工作区输入来源按根与节点隔离只读，目标工作区为唯一写入位置，无 Topic 工程使用独立 `workspace/`。

**U14 过渡方案（历史基线，已通过用户验收）**：以显式边和稳定边 ID 取代单父拓扑；现有有效单路径保留运行，其余尚无安全执行设计的拓扑先明确拒绝运行，不删边、不扩大工作区授权。候选来源独立保护；U14 当时允许的来源替换与跨树迁移已由 U24 从当前实现移除。当前连接规则见 U21～U24 与 [ADR-031](decisions.md#adr-031-箭头目标端原子重连已评审)。

**U15 运行扩展（已通过用户验收）**：单路径仍使用既有 v2 快照；无 Topic 或 DAG 汇合使用 v3 输入快照，完整冻结被选输入边、顺序/角色、祖先子图、不可变产物版本与输出绑定。全部直接输入默认纳入候选，运行前允许取消可选输入及重排；所有选定边及其必要祖先参与校验，不兼容输入显式拒绝。共享祖先按节点 ID 去重但保留来源关系。目标节点原工作区为写入位置；各输入根只读并按 `inputs/<rootId>/<nodeId>/` 隔离；无 Topic 工程使用独立工程工作区。细节见 [ADR-030 U15 实施决策](decisions.md#adr-030-多上游无环图与版本引用草案)。

## M2-11～13 目标架构草案：本地 Agent 与脚本闭环

> 用户已选择将 RM-018 的本地脚本子范围纳入 M2-11～13；M2-11A 设计、M2-11B 工程格式/图领域模型及 M2-11C 发送快照/上下文/运行授权均已验收（M2-11C 于 2026-11-07 验收）；M2-11D 受限结果提交已于 2026-11-07 通过用户验收；M2-12A 工作台已于 2026-11-08 通过用户验收；M2-12B 已于 2026-11-08 通过用户验收（实现与自动化自检完成；真实浏览器交互未执行）；M2-13 已于 2026-11-08 通过用户验收。M2-00～10 的实现与验收仍作为旧节点模型历史基线保留。RM-019 云端和 RM-020 视频输出/渲染不在当前范围。

```text
Topic 节点（本地运行）
    │ ValidateStructuredPayload(topics)
    ▼
Candidate 节点（绑定 topics artifact + 0 基索引）
    │
    ▼
Prompt 节点（任务与约束） → Agent 节点（本地一次性运行） → Script 节点（script@1 版本）
             ▲                                           │
             └──────────── 后续分支 ←────────────────────┘
```

- 节点连接矩阵仅允许 `topic → candidate`（应用生成）、`candidate → prompt`、`prompt → agent`、`agent → script`、`script → prompt`。candidate/script 可拥有多个 prompt 子节点；每个 Agent 至多一个直接 script 输出。Go 命令层维护单父、无环、类型组合、运行锁与跨树 steps 迁移，前端只提交意图并渲染权威快照。
- Topic 有效输出按现有 `topics` Schema 校验后，以可恢复事务写不可变 artifact 并生成候选节点；Candidate 以 `(artifactId, candidateIndex)` 固定来源。Topic 锁定内容/执行。Prompt 只存任务与约束，不运行；Agent 是本地执行入口。
- Agent 运行快照包含当前 root→Agent 路径、候选来源版本、prompt 任务/约束、输出绑定（或未绑定状态）、`script` Schema 版本及授权的产物版本。运行时上下文从快照构建；改挂仅影响之后的运行，旧运行和结果的来源不跟随实时图变化。
- Agent 的 `reply` 只允许 `script@1`。无指定输出时，合法回复原子创建直接脚本节点；指定空节点时自动追加首个版本；已有版本时产生待确认结果，确认时验证基准版本并追加，不覆盖旧版本。所有版本引用内容寻址 artifact；结果提交不会自动执行下游。无效/越权/过期结果不得改图或脚本版本。
- 新工程使用 `project.json` v2，不自动迁移 v1；读取旧版本返回 `UNSUPPORTED_VERSION`，不可兼容工程不阻塞其他有效工程列表、新建或打开。M1 sessions 导入直接创建 v2 工程。`bin` 指定旧工程的清理为 M2-11B 一次性手工动作，不进入启动逻辑；`bin` 外旧工程不删除、不自动迁移。
- 本阶段继续使用现有本地 Agent 适配器与绿色版路径边界。通用文件/Bash 能力由本地 Agent 执行环境提供；应用 MCP 仅提供受运行授权的应用交互和必要的快照查询。保留 RM-017 Bash 协作式门禁残余风险，不宣称 OS 沙箱。
- 云端执行、用户账户/上传/隔离/计费留 ADR-028/RM-019；视频节点、视频产物、DSL/前端代码选择与渲染导出留 RM-020。不得将这些能力描述为 M2-11～13 已实现。

## 工作台交互优化目标架构（U0 已确认，待实施）

该独立批次安排在 M2 验收之后、M3 开始之前，不回改 M2 历史验收。交互与数据决定见 [ADR-029](decisions.md#adr-029-工作台布局与请求呈现)。

- 节点工程布局持久化 `position`、必需 `size` 和可选 `collapsed`。当前开发格式为 `project.json` v3；U2 通过原子布局命令提交坐标和展开尺寸，U13 通过独立 `SetNodeCollapsed` 命令保存折叠状态，均返回工程作用域回执并递增 revision；折叠显示高度 56 画布像素，保留展开尺寸，展开恢复原尺寸。v1/v2 不迁移。纯布局/折叠修改允许发生在内容运行锁期间，但不得改变图拓扑、运行路径、上下文哈希、artifact 或 stale 状态。
- 开发期工程持久化格式可直接演进，不为既有开发工程提供迁移、旧版读取或双向兼容；旧开发数据可以无法打开并被丢弃。稳定发布前再冻结 schema 和兼容政策。
- Script 正文只通过 `projectId + scriptNodeId + version` 查询；服务端验证节点版本确实引用目标 CAS，再返回已校验的 `script@1` 内容。禁止 UI 以任意 hash 读取产物。
- Pending 摘要必须携带足以定位发送时冻结输出目标的信息。Script 请求归属不从实时 Agent 子节点推断；后端仍重验绑定与版本基准。
- 画布菜单仅提交既有 Go `AddNode` 意图，不改变连接矩阵。Agent 面板与卡片入口共用现有 run/pending 状态和身份；关闭/收起面板不停止运行、不清除请求、不自动授权。

## M2-11D 当前实现边界（用户已验收，2026-11-07）

- `workflow.SubmitRunReply` 校验 v2 快照、工程路径、kind/schema 契约、绑定目标及活动运行锁；有效 topics 在一个 revision 事务中提交 CAS artifact、Topic round、锁定状态、Candidate 节点与结果回执。Agent Script 无绑定时创建直接 Script 并写首版，绑定空 Script 时写入首版，已有版本时保存绑定目标/基准版本的 pending。
- 确认仅对仍匹配的 Agent→Script 绑定和基准版本追加新 ScriptVersion；取消保留旧版本。已提交结果不启动下游。Request ID 和同运行结果去重由 pending 回执实现，冲突拒绝；MCP `reply` 保持原始 payload 与 `RunLifecycle.WithActiveRun`，自动结果不记录为人工 pending。
- `pending.txn.json` 以 project revision 区分未提交回滚与已提交恢复；已提交恢复核对 Candidate/Script 与 pending/artifact 的图关联后补齐 CAS/index。组件测试和未覆盖项见 `docs/dev/evidence/m2-11d.md`。前端工作台、Wails/WebView2、真实 CLI 与 M2-13 端到端集成仍未验收。

## M2-11C 当前实现边界（已验收，2026-11-07）

- `workflow.BeginRun` 在图命令共用锁内生成发送快照并允许 Agent 作为运行入口；Prompt 不可独立运行。运行锁覆盖 Agent 祖先路径及快照中指定的直接 Script 输出；路径外兄弟仍可编辑。
- `RunExecutionSnapshot` 固定工程/路径、Candidate 的来源 artifact 与索引、Prompt/Agent 参数、祖先 Script 精确版本、输出绑定基准和 `topics@1` / `script@1` 输出契约。上下文使用快照解析单个候选、当前 Prompt 完整任务/约束及祖先 Script 版本；不要求中间 Prompt 有旧式 applied round。缺失的 Candidate/Script 产物显式失败，祖先产物按既有预算规则降级。
- 运行期图与 artifact 查询只使用快照路径投影和冻结 artifact 引用，不读取 `Project.Current` 来替代发送时数据。Run-scoped MCP 不再注册通用文件工具；本地 Agent 内置工具读取限制为运行路径祖先与 exe 同级 `runtime/`，写入限制为当前节点 `steps/`。M1 legacy MCP 文件工具保留；Bash 仍为 RM-017 协作式门禁，不是 OS 沙箱。
- M2-11D 受限结构化 `reply`、topics Candidate 原子生成和 Agent Script 自动建节点/首版/版本确认追加已实现，并于 2026-11-07 通过用户验收；M2-12A 新模型工作台已于 2026-11-08 通过用户验收。M2-11D 状态与门禁见 `docs/dev/evidence/m2-11d.md`，M2-12A 自检见 `docs/dev/evidence/m2-12a.md`。

## 目标架构草案：本地工作台 + 可切换 Agent（云端方向待评估）

> 以下云端方向仅为 ADR-028/RM-019 的后续评估参考，不属于当前 M2-11～13 计划，也未实现。

```text
桌面工作台 / Workflow / 上下文构建 / 输出契约 / 本地工程
        │                         ▲
        │ 位置无关任务快照         │ 事件、应用交互、结果
        ▼                         │
     统一 Agent 执行端口 ──────────┘
        ├── 本地适配器 → 本地 Agent + 本地工作区 + 应用交互
        └── 远程适配器（未来评估） → 云端运行服务 + 隔离工作区
```

- 云端运行时，桌面端需明确提示上下文会发送到云端；素材仅在用户选择后上传。未评估账户、鉴权、隔离、留存、资源与计费策略前，不实现或宣称该能力。
- 远程运行必须使用位置无关的任务与文件引用；本机绝对路径及 MCP 配置仅属于本地适配器。具体传输协议待 ADR-028 后续评估。
- 视频输出形式与现行 ADR-007 场景 DSL 决策尚未统一；本地脚本闭环不执行生成代码，不实现视频渲染或导出。

> 下文第 1～14 节描述 M2-00～10 旧节点模型的基线架构和实际实现；与上方 M2-11～13 目标冲突时，需按阶段区分，不得将旧基线写成新目标实现。

## 1. 目标与约束

| 目标 | 约束 |
|---|---|
| 本地、绿色、单 exe | 不写 AppData；不要求管理员权限 |
| 确定性渲染 | 画面是时间 `t` 的纯函数 |
| Agent 可替换 | domain 不出现供应商专有名词 |
| 可并发 | 多链路、多运行、队列 |
| 可恢复 | 工程原子写入；运行历史可回看；未完成运行标记中断 |

## 2. 技术栈

| 层 | 选型 | 备注 |
|---|---|---|
| 桌面壳 | Wails v3.0.0（锁定） | 系统 WebView2 |
| 后端 | Go 1.26+ | 单主进程 + Agent host 辅助进程 |
| 前端 | React 19 + TypeScript + Vite | |
| 画布 | React Flow | DOM 节点 |
| 渲染 | Canvas2D | `draw(t)` 纯函数 |
| 编码 | WebCodecs + mediabunny | H.264 + AAC |
| 存储 | JSON + 内容寻址 | 无数据库 |
| 日志 | zap + lumberjack | UI 日志面板 |
| TTS | edge-tts | 可替换适配器 |

## 3. 分层

```
presentation  Wails 窗口 / React 画布 / 渲染引擎
      ↓
handler       project / workflow / run / artifact / render / media
      ↓
service       project / workflow / run / context / render / media
      ↓
domain        entity / valueobject / event / port
      ↑
infra         json / claudecli / edgetts / renderer-bridge
```

依赖规则：

- domain 不 import 任何 `internal` 实现包。
- service 只依赖 domain。
- infra 实现 domain 端口。
- handler 只做参数转换与错误映射。

## 4. 模块

| 模块 | 职责 |
|---|---|
| `domain/entity` | Project、Graph、Node、Round、Run、Pending、Artifact；Chain 为派生视图，不持久化 |
| `domain/valueobject` | NodeType、Hash、OutputKind、CandidateIndex、ChainPath、ContextVersion、TokenBudget、SceneDSL、Theme、EnvironmentInfo、LogEntry |
| `domain/event` | 领域事件 |
| `domain/port` | ProjectStore、ProjectSession/ProjectAccess、RunStore/Provider、PendingStore/Provider、ArtifactStore/Provider、ContextHasher/RunContextBuilder、ConfigStore、M1Migrator、WorkspaceReader/RunWorkspace/Provider、GraphReader、ArtifactReader、ReplySink、RunLifecycle/PendingObserver、RunEventPublisher、AgentDriver、RunToolServerFactory、RunPermissionFactory、RunConfigPaths、ScopedPathResolver、EventBus、PermissionGate、QuestionGate、Media、CLIProbe、WebView2Probe、LogTailer |
| `service/project` | 工程生命周期、迁移、自动保存 |
| `service/system` | M0 环境自检、最近日志聚合 |
| `service/run` | 运行生命周期、一次性 Agent 会话、TurnGate、每运行 MCP/token、transcript |
| `service/context` | 路径上下文、候选解析、token 估算与预算、哈希、工作区清单 |
| `service/permission` | 三档权限、120s 超时、allow-run、审计 |
| `service/workflow` | 图连接、断开与目标端重连、图校验、运行锁、pending 与受限运行结果提交/确认；提供 run-scope 图/节点/产物读取 |
| `service/render` | 渲染任务、轮次、缓存 |
| `service/media` | TTS、音频探测、导出 |
| `infra/media/edgetts` | TTS 适配器 |
| `infra/renderer/bridge` | 前端渲染器桥 |
| `infra/eventbus/inproc` | 进程内事件总线 |
| `infra/paths` | 绿色根目录、目录创建与写权限探测 |
| `infra/environment` | Claude CLI、WebView2 探测 |
| `infra/logging` | zap + lumberjack、日志 tail |
| `infra/winmsg` | Wails 启动前的原生错误提示 |
| `infra/agent/claudecli` | Claude SDK 适配、原生 CLI、一次性运行、工具注入、事件映射 |
| `infra/agent/mcp` | HTTP MCP 服务、每运行 token、应用交互与运行快照查询、artifact 分块读取；run-scoped 不代理通用文件工具 |
| `infra/agenthost` | Windows stdio 代理、隐藏窗口、Job Object |
| `infra/persistence` | `project.json`、`runs.json`/`runs/`、`pending.json`、`pending.txn.json`、artifact、`config.json`、迁移 |
| `infra/eventbus` | 预留；M2 的 Wails 事件桥仍在 `internal/app/eventbus.go` |
| `infra/audit` | 独立 audit.log（含 runId/treeId/nodeId/chainId） |
| `infra/workspace` | topic 树路径叠加读取（当前节点 → 祖先 → 根 `runtime/`）、节点写作用域、本地 Agent 内置工具路径 guard；M1 direct-view MCP 保留 |

## 5. 进程与并发

- 单主进程；前端在 WebView。主 GUI 在项目/运行恢复前取得单实例锁；每次 Agent 运行通过同一 exe 的 host 辅助进程管理原生 CLI（隐藏窗口 + Job Object），不参与应用状态。
- Claude Agent SDK 的 CLI 路径指向 AudioUI host，因此关闭 SDK 对 host 的重复版本探测；原生 CLI 仍在每次运行前由 `ResolveNative` 校验。`-v`/`--version` 均在应用路径解析和数据恢复之前无副作用退出。
- 每次节点执行一个一次性运行；运行与该运行路径绑定，运行之间不共享 Agent 上下文。
- M2 全局同一时间只允许一个在途运行；M5 并发上限 3，按在途运行计数，队列全局 FIFO，可取消、停止、调整顺序。
- 同一节点同一时间只允许一个运行；运行/排队路径（topic 根 → 运行节点）与共享祖先只读，路径外分支可编辑。
- 链 = topic 根到末端节点的派生路径；分支产生多条共享前缀的链。
- 新增连接、断开和目标端重连不迁移已有 `steps`；保留已绑定的 `workspaceRootId`，需要运行但身份不匹配时明确拒绝。历史 U14 来源替换与跨树迁移已由 U24 移除，不作为当前可调用能力。
- 渲染任务串行或按资源上限并发；导出排队。

## 6. 数据流

### 6.1 Agent 生成

```
节点「执行」
  → RunService 获取全局 TurnGate，Workflow 原子验证并锁定 topic 根到目标节点的路径快照
  → ContextService 从同一工程快照构建路径上下文（候选端口解析 + 最新轮次 + 任务 + 工作区清单 + 契约）
  → 创建 per-run MCP 配置、MCP 服务、权限/问题 broker 和一次性 Agent 会话
  → 持久化运行记录并发布带 projectId/runId/treeId/chainPath/seq 的 `run:<type>` 事件
  → 适配器解析 stream-json
  → reply(kind) 经 Workflow 校验后写入 pending（无效也保留原文）
  → UI 提示待应用
  → 用户点击应用
  → Workflow 校验 ancestorHash/paramsHash，写 artifact、追加轮次、锁定、下游 stale
```

M2-04 的 `service/context.Builder` 从工程快照推导真实路径，并要求 `RunWorkspaceReader.Scope()` 与工程、树、目标和路径一致；祖先产物只取最新已应用轮次及对应 topic 候选。上下文只包含工作区文件清单，不读取文本或二进制文件正文。预算降级、三种哈希和清单限制见 ADR-026。`InputHashes` 不读取工作区，供待应用校验复用；M2-07 记录首个 `AssistantMessage.Usage` 的首次请求 input tokens、估算、预算与是否超预算。缺少该 usage 时不伪造 0。

选题运行入口先以发起时的 `projectId` 保存参数并等待其 `GraphMutationReceipt` 对应的权威快照；再调用 Wails `RunService.Start(nodeID, projectID)`。`workflow.BeginRun` 在图命令共用的互斥锁内核验预期工程 ID，再从该工程快照取得路径并加锁；工程已切换时拒绝启动且不遗留运行锁。启动 RPC 返回应用层 `RunStartResult`（运行记录或结构化错误）；`CONTEXT_TOO_LARGE` 可附 `estimatedTokens` 与 `tokenBudget`，由 UI 按字段呈现。该 DTO 属于应用 RPC，不改变 AgentDriver、CLI stream-json 或 MCP 协议。

### 6.2 渲染

```
render 节点
  → 组合节点的叠加视图
  → SceneDSL 解释
  → Canvas2D draw(t) 逐帧
  → WebCodecs 编码
  → MP4 上传/落盘
```

### 6.3 导出

```
export 节点
  → 选择视频 + 音频 + 字幕
  → 分段/整片编码
  → Go 写入 artifacts
  → 生成 manifest.json
```

### 6.4 图命令层

```
UI / handler
  → service/workflow 串行命令（AddNode / Connect / MoveNode / UpdateNodeParams / SelectNode）
  → 从 ProjectSession 取快照副本
  → 校验：单父树、无环、自连、topic 根、候选端口、锁定与运行路径
  → Connect 需要改挂时确认；跨树先移动子树 steps（可回滚）
  → 成功后 revision+1（SelectNode 除外）并原子保存 project.json
  → OnChange(projectId, revision, "graph")；SelectNode 不广播
```

- 图写入只在 `service/workflow`，handler 只做参数转换；`ProjectSession.Save` 是唯一持久化入口。变更回调带写入快照所属的 projectId，不在 workflow 锁内二次查询当前工程。
- `parentCandidate` 为 0 基；候选数量从父 topic 已应用 `topics` 产物读取，不复制到 project.json。工作台列出 Topic 最新批次时按最新 round 读取；Candidate 节点则按自身冻结的 round、artifact、run ID 与索引精确读取，不能用 Topic 最新批次替代历史来源。不存在来源或来源不匹配时失败关闭。
- 待应用摘要来自工程作用域工作台快照；`GetPending`、`ApplyPending`、`DiscardPending` 与 `GetTopicCandidates` 均携带调用方的 `projectId`，在工程操作锁内校验活动工程，避免工程切换竞态将请求路由到另一工程。
- `AcquireRunLock` 记录 topic 根 → 运行节点的真实父子路径；路径节点与共享祖先只读，路径外分支可编辑。`EnsureExecutable` 拒绝内容锁定、运行路径与草稿节点。
- `SelectNode` 只写 `activeNodeId`，不递增 revision、不触发 `OnChange`。
- 链由 `entity.Graph.LeafChains` 派生（`c_<tail>`），不落盘；M2-08A 的 `WorkspaceView` 与 `GetWorkspaceSnapshot` 组合节点、pending 摘要、run 摘要、派生链和路径锁。

### 6.5 工作台快照与事件同步

- `workspace:changed` 的工程 ID 来自 project 生命周期回调、workflow 已保存的工程副本或运行锁记录；原因限定为 `project`、`graph`、`pending`、`run_lock`。事件携带当前持久化 `projectRevision`。
- 外层工作台 `revision` 由应用进程内协调器递增，不落盘，也不替代 `project.revision`。快照组装前后核对工作台版本和工程 ID；读取期间发生相关变化时重试，持续变化则返回 `WORKSPACE_CHANGED`。
- workflow 在同一命令锁下读取图、pending 索引、`Graph.LeafChains` 与锁集合；pending 摘要不含正文。运行历史通过明确的 projectId 读取，并叠加活动运行内存状态；锁已取得但运行记录尚未落盘时提供临时 starting 摘要。
- `GetRunSnapshot` 在同一 run 状态锁下复制记录、事件 `lastSeq` 和未决权限/问题请求。事件序号与 transcript、请求、pending ID、状态更新一起提交；Wails 发布在 run 状态锁释放后进行，事件发布按 run 序号串行化。序号不写入 `runs.json`。

## 7. 存储

```
<exe>/
├── data/
│   ├── config.json                    # lastProjectId、contextTokenBudget
│   ├── projects/<id>/
│   │   ├── project.json               # 元信息、图、节点、轮次（链为派生视图）
│   │   ├── pending.json               # 待应用索引
│   │   ├── pending.txn.json            # pending 跨文件事务意图与恢复点
│   │   ├── pending/<pendingId>.json   # 原始结构化输出（含无效）
│   │   ├── artifacts/<sha256>/        # 应用后的不可变产物
│   │   ├── runs.json                  # 运行索引（含 chainPath）
│   │   ├── runs/<runId>.json          # 上下文/预览 + transcript
│   │   └── trees/<rootTopicId>/steps/<nodeId>/  # topic 树 cwd 与节点增量
│   ├── agent/<projectId>/<runId>/mcp.json    # 每运行 MCP 配置
│   ├── backup/m1/                     # M1 会话与工作区备份（原文件不移动）
│   ├── workspace/chain_default/       # M1 遗留（只读备份）
│   └── cache/
├── runtime/                           # exe 同级，随包共享只读运行时资源
├── logs/
│   ├── app.log
│   └── audit.log                      # 权限审计（runId/treeId/nodeId/chainId）
└── webview2/                          # WebView2 用户数据
```

共享只读运行时固定为 exe 同级 `runtime/`，随绿色包分发；应用不创建或修改该目录，MCP 逻辑读取视图把它作为最低优先级。`data/runtime/` 不使用（RM-013 已按用户决策纳入 M2-03）。

M2 收口后 `sessions.json` 不再写入；M2 开发期保留 M1 Wails binding 以便前端迁移，旧会话服务已禁用且不会启动 Agent，迁移不删除原文件。M2 首次启动把当时的 `activeChainId` 导入为只读运行。Agent profile（默认 `~/.claude`）是适配器例外，不属于应用数据。

- 原子写入：临时文件 + `Sync` + 重命名；新建工程与迁移先在 `data/projects/` 下的隐藏 staging 目录（`.creating-*` / `.m1-migration-*`）写完整目录，再整体重命名到 `projects/<id>`。
- 工程级锁：单实例锁；所有写命令按 `workflow.mu → ProjectSession` 操作锁排序。`ProjectSession.WithExclusive` 与 `New/Open` 共用操作锁，pending 多文件事务期间工程不能切换。
- Schema 版本：`project.json`、`pending.json`、`pending.txn.json`、`runs.json` 带 `version`；历史上 U16 将 `project.json` 升为 v5，Script 来源边持久化 `scriptVersion`（0 表示未绑定），Candidate 来源包含运行 ID 以区分相同 artifact 的不同批次（当时 v1～v4 开发工程不迁移）。当前 `V1-1` 已将 `project.json` 升为 **v6**：边统一采用 `sourcePort + edgeRole + sourceVersion`（移除 `scriptVersion`），多模态节点采用 `assetVersions`，拒载 `v1～v5` 开发工程（返回 `UNSUPPORTED_VERSION`）。`V1-2` 在 `artifacts/<sha256>/` 中新增双轨流式 `MediaArtifactStore`（`media_blob` + `meta.json`）。`config.json` 无版本，缺省预算在读取时归一为 1,000,000。
- 运行索引/详情：`runs.json` 只存摘要；`runs/<runId>.json` 存 transcript 与上下文预览。先写详情再写索引；索引引用缺失详情视为损坏，孤立详情不进入列表。
- pending 原文与索引分离；创建/应用/丢弃先原子写 `pending.txn.json` 和必需原文/CAS，再保存带目标 revision 的 `project.json`，最后更新 `pending.json` 并删除日志。工程加载/打开按 base/target revision 回滚未提交事务或幂等重放已提交事务；日志损坏、revision 无法判定或恢复失败时拒绝暴露工程。原文上限 256 KiB，无效 Schema 也保留原文；`pending` 与 `invalid` 计入每树 50 条上限，应用/丢弃释放名额。
- 结构化产物规范化使用保留 `json.Number` 精度的确定性 JSON；payload SHA-256 为 CAS ID。`Round.Kind` 是当前产物种类的授权真相，CAS `meta.json` 仅为首次写入元数据；元数据种类不一致时按轮次种类校验 payload。
- `contextTokenBudget` 默认 1,000,000；上下文估算与实际 usage 记入 run。
- 单实例锁取得后，运行管理扫描所有工程，把残留 `starting`/`running` 记录标记为 `interrupted` 并删除其 per-run MCP 配置；运行记录继续保留作历史。
- 每次运行的 MCP 配置位于 `data/agent/<projectId>/<runId>/mcp.json`；适配器在启动前验证文件存在、可读且 JSON 有效，Windows host 在启动原生 CLI 前再次检查文件可读；运行终态先关闭 CLI 与 MCP 服务，再清理整个 run 目录。`runs.json` 仍只存摘要，运行详情最多保存 500 条 transcript 项与不超过 16 KiB 的上下文预览。
- 运行看门狗按 60 分钟无有效进展计时；流式消息、工具/权限/问题事件和活动 MCP 请求会重置计时，不按固定总时长终止仍在工作的运行。
- 工程 ID、节点 ID、运行 ID、pending ID 只使用 `[a-z0-9_]`，由程序生成；迁移使用确定性 ID。

### 7.1 M1 迁移

- 触发：`data/sessions.json` 存在，且完成标记 `data/backup/m1/migration.json` 尚未写入。
- 产物：默认工程与 topic 根均命名「M1 迁移」；只导入 `activeChainId` 的 transcript，状态 `imported`、`chainPath=[root]`，不导入其他链、不 resume。
- 工作区：旧 `data/workspace/chain_default/` 复制到 `projects/p_m1_migration/trees/<root>/steps/<root>/`。
- 备份：`sessions.json` 与旧 workspace 复制到 `data/backup/m1/`；原文件不移动、不修改，M1 会话服务在迁移后仍可读取。
- 失败：备份、staging 或重命名任一步失败返回 `MIGRATION_FAILED`，清理 staging，不创建半成品工程；损坏 `sessions.json` 不重建。
- 重试：失败后下次启动重新执行；工程目录已存在但标记缺失时补写标记，不重复导入；标记存在而工程被删除时不再从旧 `sessions.json` 重建。config 的 `lastProjectId` 为空时指向迁移工程。

## 8. 叠加视图

topic 树 cwd = `data/projects/<id>/trees/<rootTopicId>/`；MCP 逻辑读取顺序：当前节点 `steps/<node>` → 路径祖先 → 根 `runtime/`。内置 Read/Glob/Grep 仅能读取当前运行路径的实际 `steps/<nodeId>/`；需要逻辑合并与 runtime 回退时使用 MCP 只读工具。

- 同一 topic 树内分支共享工作区；读取按当前运行路径叠加；其他 topic 树不可读。
- MCP `read_file` / `list_dir` / `grep` / `stat` 使用逻辑只读视图：当前节点 → 实际路径祖先 → exe 同级 `runtime/`；同名条目由更高优先级层遮蔽，list/grep 只返回合并后的可见路径。
- MCP 路径为相对逻辑路径；越界、兄弟节点、`steps/` 物理目录、`artifacts/`、`runtime/` 等保留目录名与 reparse point/junction 拒绝；读取、列表、grep 都有大小/条数上限。
- 内置 Read/Glob/Grep 的实际文件路径只允许当前运行路径上的 `steps/<nodeId>/`；Write/Edit/NotebookEdit 只允许写 `steps/<当前运行节点>/`，并保留交互确认。
- Bash 仍为协作式门禁，不能可靠解析同树兄弟读取与所有写目标，残余风险登记 RM-017；其他 topic 树、越界与受保护路径硬拒绝。
- 渲染前组合成临时构建目录，不污染其他树。

## 9. Agent 桥接

- 每次运行启动本机 HTTP MCP 服务，`127.0.0.1:0`，每运行独立 token（绑定 runId/treeId/nodeId）；结束即删配置。
- 使用 Claude 适配器：`claude-agent-sdk-go v0.10.0` + 原生 `claude.exe` + `--strict-mcp-config`；不使用 SDK 的临时 MCP/stderr 文件。
- 系统面板与运行入口共用原生 CLI 解析规则（路径、最低版本及 shim 解析）；每次 `RunService.Start` 重新解析，CLI 在当前进程环境中变得可发现后可直接重试。
- Windows 通过 agent host 代理启动原生 CLI，`CREATE_NO_WINDOW` + Job Object 回收进程树。
- 运行级会话：App 构建上下文，首条消息注入；不依赖 Agent 记忆，不使用 resume/fork；Adapter 细节留在 `infra/agent/claudecli`。
- `RunSpec` 注入 M2 工具集与系统提示；`AgentRun` 表示运行内会话，不硬编码 M1 工具列表；MCP 工具按 runId/projectId/treeId/nodeId/chainPath 绑定；`get_graph`/`get_node` 只暴露路径快照，`read_artifact` 按祖先轮次授权并对 topic 产物过滤当前候选。
- `RunLifecycle` 为 MCP 工具调用提供活动运行租约；Agent 事件和权限应答也受运行租约保护。终止先拒绝新租约，等待已开始的操作结束，再关闭 CLI/MCP、删配置并释放图锁与全局 TurnGate。
- 每运行创建独立权限/问题 broker；权限由 `PreToolUse` 硬门禁 + `CanUseTool` 交互确认。审计独立 `logs/audit.log`，含 runId/treeId/nodeId/chainId。
- `RunService` 暴露启动、历史列表/详情、`GetRunSnapshot`、中断、权限应答和问题应答；工程切换在运行期间返回 `BUSY`。M2-08B 接入前端 store 与事件订阅。
- 前端渲染器通过 `RendererPort` 桥接：事件下发任务，完成回调。
- 能力位为 false 时走降级路径；M2 不依赖 Resume。

## 10. 安全与权限

| 面 | 措施 |
|---|---|
| 网络 | 仅 127.0.0.1；随机端口；每运行 token 鉴权 |
| 路径 | 读当前路径祖先叠加；写当前运行节点；其他 topic 树拒绝；产物只由 UI 应用 |
| Bash | 三档：自动允许 / 需要确认 / 直接拒绝 |
| 工具 | MCP 工具按档位确认；高风险每次确认 |
| 日志 | 本地；`logs/audit.log` 记录权限决策，允许失败即拒绝 |
| Agent profile | 默认复用 `~/.claude`（`--setting-sources=user` 读取用户级凭据/hooks）；项目级 settings 不加载；不在应用内复制凭据；便携 profile 记 RM-014 |
| 隐私 | 无应用遥测；Claude 请求由 CLI 自身发出 |

## 11. 绿色发布

- `os.Executable()` 定位根目录；开发用 `AUDIOUI_HOME` 覆盖。
- 首次启动创建 `data/`、`logs/`、`webview2/`，逐目录探测写权限。
- WebView2 用户数据目录重定向到 `webview2/`；启动前检测运行时，缺失时原生提示。
- 目录不可写时报错，不写 AppData。
- 单实例锁；二次启动 Restore/Show/Focus 已有窗口。
- zap + lumberjack 写入 `logs/app.log`；最近日志由 tail 接口读取。
- 版本从 `VERSION` 经 Taskfile 注入 `main.version`，关于入口与 `--version` 显示。
- 发布 zip：exe + runtime + docs + checksums。

## 12. 失败处理

| 失败 | 处理 |
|---|---|
| CLI 缺失 | 禁用 Agent，提示安装；M0 显示横幅，不阻止启动 |
| WebView2 缺失 | 原生中文提示与下载地址，退出；不写 AppData |
| 目录不可写 | 原生中文错误，退出；不回退 |
| 日志写入失败 | 启动失败并提示；不静默 |
| 运行中断（重启/退出） | 标记 `interrupted`，保留历史，重新执行节点 |
| M1 迁移失败 | 保留原 `sessions.json` 与 workspace，显示错误与备份路径，不自动重建 |
| 工程文件损坏 | 明确报错并保留原文件；不静默重建或覆盖 |
| 渲染失败 | 保留旧预览，记录日志 |
| 写盘失败 | 回滚临时文件，保持旧状态 |
| MCP 断开 | 本次运行失败；重新执行节点启动新运行 |

## 13. 测试策略

- domain：纯单元测试。
- M0：路径解析/创建、CLI 探测、WebView2 探测、日志 tail、版本一致性；`--self-check` 无 GUI 自检。
- M1：路径 guard、权限三档/超时/审计、MCP token/工具、事件映射回放、原生 CLI 解析、Windows host。
- M2：工程读写/迁移、树与命令层、自由改挂与子树移动（含跨树迁移与回滚）、候选端口解析、运行路径锁、上下文构建与 token 预算、运行生命周期与 TurnGate、重启中断恢复、pending 应用、MCP 跨树访问拒绝、事件缺口、前端叶子链与运行分组。
- 协议：stream-json/control 事件回放测试。
- 渲染：golden frame 对比。
- 集成：工程读写、队列、删除、回收。
- 发布：干净 Windows 冒烟测试。

## 14. 目录

```
main.go                    # Wails 入口 + agent-host 模式
internal/
  agenthost/               # Windows stdio 代理、Job Object
  domain/{entity,valueobject,event,port}
  service/{project,workflow,run,context,render,media,mediagen,system,permission}
  handler/
  infra/{persistence,agent/{claudecli,mcp},media,mediagen/seedance,secrets,ffmpeg,renderer,eventbus,paths,environment,logging,winmsg,workspace,audit}
  app/
frontend/
  src/{canvas,nodes,engine,stores,api,ui,hooks,styles}
build/                     # Wails 构建资产（跟踪）
runtime/
docs/
```

入口放根目录而非 `cmd/`：Wails 的 `//go:embed all:frontend/dist` 不能跨包目录，见 [ADR-015](decisions.md#adr-015-wails-入口保留在仓库根目录)。
