# AudioUI

本地运行的、以节点图编排的 AI 视频生产工作台：基于 Go v6 多模态显式边 DAG 与本地 Agent/MCP 运行时，目标是在一张无限画布上结合**生成式视频节点（如 Seedance）、配音与时间戳对齐、Web 声明式帧组件合成与自检闭环**，直接在工作台内一键输出完整 MP4 成片。

> **当前状态**：M0、M1 已验收，M2 已于 2026-11-08 通过用户整体验收；M2 后工作台交互优化（U1～U7、U9、U10～U25 已通过用户验收；U8 按离线能力核对范围完成、WebSearch 未接入、AC-U-18 未验收）及前后端代码质量专项 Q-0～Q-7 已通过验收（专项出口完成）；RM-020 **`V1` 阶段（`V1-1～V1-4`）均已通过用户验收**（`V1-1`/`V1-2` 2026-11-29、`V1-3`/`V1-4` 2026-12-02），`V2-1`（`audio` 节点契约、纯 Go `edge-tts`、OpenAI 兼容云端 TTS 与本地音频/SRT 导入后端闭环）、`V2-2`（Whisper CLI / 云端 ASR 对齐器、FFmpeg 静音切分与节拍提取、`RealignAudio`、三供应商 DPAPI 凭据与前端 `AudioNode` 试听/时间轴闭环）与 `V3-0`（离屏 WebView2 隔离与逐帧确定性探针 `--probe-renderer`）均已完成代码、离线自检与本机实测、**待用户验收**，`V3-1～V4` 尚未开始。以[路线图](docs/dev/roadmap.md)为准。
> **平台**：Windows 11 · 绿色版单 exe · 应用数据落在 exe 目录（Agent 自身凭据除外）。
> **范围**：RM-018 本地脚本子范围已纳入并验收；RM-019 云端待评估；RM-020 视频生成方案草案见[混合视频生成工作台方案](docs/plans/active/video-generation-workbench-plan.md)（待评审）。


---

## 文档

文档入口和分类索引统一在 [docs/README.md](docs/README.md)。查看当前进行中的计划、M2 阶段手册或已完成阶段计划，请从[计划导航](docs/plans/README.md)进入。

常用入口：[视频工作台重定位方案（草案）](docs/plans/active/video-generation-workbench-plan.md) · [当前工作计划](docs/plans/active/canvas-workbench-optimization-plan.md) · [M2 阶段任务手册](docs/plans/stages/M2/m2-workplan.md) · [路线图](docs/dev/roadmap.md) · [开发流程](docs/dev/process.md)。

使用 Claude Code 开发时，先读 [CLAUDE.md](CLAUDE.md)。

---

## 技术栈

| 层 | 选型 |
|---|---|
| 桌面壳 | Wails v3.0.0（Windows WebView2） |
| 后端 | Go 1.26+ |
| 前端 | React 19 + TypeScript + Vite |
| 节点画布 | React Flow（@xyflow/react） |
| 渲染 | Canvas2D，确定性 `draw(t)` |
| 编码 | WebCodecs + mediabunny |
| 存储 | JSON 文件 + 内容寻址产物 |
| 日志 | zap + lumberjack |
| Agent | Claude Code CLI，stream-json + MCP HTTP |
| TTS | edge-tts（Go 实现） |

---

## 目录

```
AudioUI/
├── main.go                 # Wails 入口（embed frontend/dist）
├── build/                  # Wails 构建资产
├── internal/
│   ├── domain/             # 值对象与端口
│   ├── service/            # 应用服务（含 workflow / media / mediagen 等）
│   ├── handler/            # Wails 绑定
│   ├── infra/              # 路径、环境探测、FFmpeg、离屏渲染沙箱与探针、DPAPI 凭据、edge-tts/OpenAI TTS/语音对齐器、Seedance、日志、Agent 适配/MCP
│   ├── agenthost/          # Windows CLI stdio host
│   └── app/                # 生命周期、窗口、单实例、自检、Agent 组装
├── frontend/               # React + Vite
├── runtime/                # 共享只读运行时
├── docs/                   # 产品、设计、阶段计划与当前计划
└── data/                   # 运行时生成（gitignore）
```

---

## 开发

```bash
# Wails CLI（v3.0.0）
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0
export PATH="$(go env GOPATH)/bin:$PATH"

# 后端
go test . ./internal/...

# 前端
npm --prefix frontend install
npm --prefix frontend run typecheck
npm --prefix frontend run lint
npm --prefix frontend run check:tokens
npm --prefix frontend run test
npm --prefix frontend run build

# 构建与运行
wails3 build
bin/audio-ui.exe
bin/audio-ui.exe --version
bin/audio-ui.exe --self-check
bin/audio-ui.exe --probe-renderer
```

`--self-check` 会在 exe 同级创建 `data/`、`logs/`、`webview2/`，并把环境、FFmpeg 与 Whisper CLI 探测报告写入 `logs/self-check.json`；`--probe-renderer` 会执行离屏 WebView2 隔离与逐帧确定性探针并将结果写入 `logs/renderer-probe.json`。

Agent 前提：使用原生 `claude.exe`（拒绝 `.cmd`），复用现有 `~/.claude` 配置（`--setting-sources=user`，因此 OAuth 登录、`settings.json` 里的供应商密钥/`apiKeyHelper`、用户 hooks 都会生效；项目级 settings 不加载）。应用数据、日志、workspace、运行记录仍在 exe 目录；Agent 自身凭据属适配器例外。切换供应商后需重启应用。

M2 起每次节点执行启动一次性运行：App 从祖先链构建上下文（只含根 → 父节点的最新已应用轮次，不含目标自身历史/兄弟/子节点），运行之间不共享 Agent 记忆，不使用 resume。上下文预算由 `data/config.json` 的 `contextTokenBudget` 控制，默认 1,000,000 tokens；目标参数保持完整，工作区文件只提供路径与大小。M2-04 已实现上下文构建器，实际运行接线及用量记录在 M2-07。Pending 后端按 runId 幂等保存结构化原文；无效 Schema 仍保留且不可应用。每个 topic 树最多 50 条活动 pending；应用后写不可变 artifact、追加轮次、锁定节点并将后代标记 stale，事务日志支持工程重载恢复。M2 每节点最多一个已应用轮次；继续迭代新增下游节点或从候选端口开分支。同一 topic 换候选按改挂确认并标记子树 stale。工作区共享只读资源固定为 exe 同级 `runtime/`；Agent 通过路径祖先 → runtime 的只读叠加视图读取，内置文件写入仅允许当前运行节点的 `steps/<nodeId>/`。

开发/诊断环境变量：`AUDIOUI_HOME` 覆盖便携根目录，`AUDIOUI_LOG_STDERR=1` 同时输出日志到 stderr，`AUDIOUI_CLAUDE_PATH` 覆盖原生 CLI 路径。

---

## 版本与发布

- 当前版本：**0.2.0（M2 已通过用户验收；0.3.0 版本与 S6 收口待另行确认）**
- 版本规范：[docs/release/versioning.md](docs/release/versioning.md)
- 发布流程：[docs/release/release-process.md](docs/release/release-process.md)
- 发布检查清单：[docs/release/release-checklist.md](docs/release/release-checklist.md)

---

## 许可证

[MIT](./LICENSE)