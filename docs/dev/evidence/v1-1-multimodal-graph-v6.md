# RM-020 V1-1 自检与工程格式 v6 多模态图模型记录

- **任务卡**：`RM-020` `V1-1`（工程格式 v6 多模态图模型、多槽位边唯一键与快照校验）
- **关联需求与验收**：`F-19`；对应 `AC-V-02`、`AC-V-03` 的图领域、持久化、Workflow 命令层与快照校验部分
- **状态**：**已完成（2026-11-29 用户确认验收通过）**（下述自检记录保留为交付时基线证据；`V1-2` 已验收通过，`V1-3` 已完成待验收，`V1-4` 及 `V2～V4` 尚未实现）
- **日期**：2026-11-29

## 1. 实现与契约核对摘要

1. **值对象与 ID 校验（`internal/domain/valueobject/`）**：
   - `project.go`：扩展 `NodeType` 至 11 类节点（既有 `topic` / `candidate` / `prompt` / `agent` / `script` + 新增 `storyboard` / `image` / `image_gen` / `audio` / `video_gen` / `video_compose`），新增 `IsMultimodal()`；定义 `DefaultEdgePort = "default"`、`EdgeRole` 枚举（`default` / `prompt` / `first_frame` / `last_frame` / `reference_image` / `reference_audio` / `reference_video` / `timeline_clip` / `audio_track`）及 `Valid()`；版本常量置为 `DAGProjectVersion = 4`、`VersionedDAGProjectVersion = 5`、`MultimodalDAGProjectVersion = 6`、`ProjectFileVersion = 6`。
   - `id.go`：新增 `ValidateEdgePort`。
2. **领域实体、图校验与快照（`internal/domain/entity/`）**：
   - `project.go`：补齐 11 类 `DefaultNodeSize`；新增 `AssetVersion` 结构及 `Node.AssetVersions`、`OutputVersionCount()`、`OutputVersionArtifactID()`；将 `Edge` 统一为 `SourcePort` + `EdgeRole` + `SourceVersion`（移除 `ScriptVersion`），提供 `NormalizedSourcePort()`、`NormalizedRole()`、`WithDefaults()`。
   - `graph.go`、`graph_validation.go`：新增 `ErrSourceVersionUnbound`、`ErrSlotInputInvalid`；`NewGraph` 在保留 `incoming`/`outgoing` 全部并行多槽位边的前提下对 `parents`/`children` 去重，新增 `EdgeBySlot()`；`Validate()` 对 v6 校验多槽位唯一键 `(sourceNodeId, sourcePort, targetNodeId, edgeRole)`、`TargetSupportsEdgeRole`、`SourceVersion` 边界及 `AssetVersions` 约束，并用 `g.outgoing[id]` 做对称 Kahn 环检测。
   - `graph_snapshot.go`、`graph_snapshot_dag.go`、`run_snapshot_validation.go`：将 v5+ 分支统一切换至 `VersionedDAGProjectVersion` / `SourceVersion` / `NormalizedSourcePort()` / `NormalizedRole()`，兼容既有多上游 DAG 与并行 `Script` 输出锁定，并在 `Agent` 运行快照生成及校验阶段显式拦截间接多模态祖先节点与非 `default` 角色边。
   - `graph_snapshot_multimodal.go`：新增 `MultimodalSlotBinding`、`MultimodalInputSnapshot`、`MultimodalRoleAcceptsSource`、`ValidateEdgeSlotCompatibility` 与 `SnapshotMultimodalInputs`，完成多模态输入槽位版本冻结、角色源类型兼容性校验与空白/冗余字段篡改校验。
3. **持久化、上下文、Workflow 与 Handler**：
   - `internal/infra/persistence/project.go` / `pending_recovery.go`：工程持久化升级至 v6，拒绝 v1–v5（返回 `UNSUPPORTED_VERSION`），载入时补齐默认 `SourcePort`/`EdgeRole`；事务恢复使用 `WithDefaults()` 与 `AssetVersions` 比较节点和边一致性。
   - `internal/service/context/builder.go` / `builder_resolve.go`：按 `VersionedDAGProjectVersion` 解析 `Edge.SourceVersion`。
   - `internal/service/workflow/`（`errors.go` / `validate.go` / `candidates.go` / `pending.go` / `service.go`）：新增 `ErrSourceVersionNotFound`、6 类新节点默认中文标题；新增多槽位命令 `ConnectSlot` / `ReconnectTargetSlot` / `SetEdgeSourceVersion`（保留 `Connect` / `ReconnectTarget` / `SetEdgeScriptVersion` 兼容默认槽位），新建与重连仅固定既有版本或保留 `0`，并在具名槽位接入 `ValidateEdgeSlotCompatibility` 源类型校验及 v6 `ExpectedEdge.WithDefaults()` 一致性比对。
   - `internal/handler/workflow.go`：新增 `ConnectRequest`、`ConnectSlot`、`SetEdgeSourceVersion`，请求字段采用强类型 `valueobject.EdgeRole`，升级 `ReconnectTargetRequest`/`ReconnectTarget` 校验 `ExpectedEdge` 非空槽位，并统一各边操作入口的 `requireProjectID` 工程 ID 校验。
4. **Wails TS 绑定与前端最小对齐（`frontend/`）**：
   - 重新生成 `frontend/bindings/`（含 11 类 `NodeType`、`EdgeRole` 强类型请求模型、`AssetVersion`、`Edge.sourcePort/edgeRole/sourceVersion` 及 `ConnectSlot`/`SetEdgeSourceVersion`）。
   - 对齐 `frontend/src/canvas/`（`NodeLayoutControls.tsx`、`nodePosition.ts`、`CanvasRelationControls.tsx`、`useCanvasRelations.ts`、`flowModel.ts` 并行边去重与 `default` 槽位过滤、`graphApi.ts`）、`frontend/src/dev/U9IntegrationFixture.tsx`（补齐 11 类节点尺寸及 `connectSlot` / `reconnectTarget` 槽位 / `setEdgeSourceVersion` 夹具实现）与前端测试夹具/回归用例（`flowModel.test.ts`、`WorkspaceCanvas.test.tsx`、`WorkspaceCanvas.realFlow.test.tsx`），未实现 `V1-4` 新节点卡片或具名槽位 Handle UI。

## 2. 分层与边界检查

- `internal/domain/` 仅依赖 Go 标准库与域内包，未引入 `internal/service` 或 `internal/infra` 实现。
- `internal/service/` 仅依赖 `internal/domain`。
- `internal/handler/` 仅做参数转换、工程 ID 规范化、错误映射与绑定暴露，不包含图校验逻辑。

## 3. 离线自动化门禁与构建结果

> 所有命令均在 `D:\vscode\AI\bilibili\AudioUI` 下以离线环境变量（`GOPROXY=off`、`GOSUMDB=off`、`AUDIOUI_LIVE_CLI=0`、`npm_config_offline=true`）执行：

| 检查项 | 执行方式与说明 | 结果 |
|---|---|---|
| Go 静态检查与主包/非 MCP 测试 | 沙盒内执行 `go vet . ./internal/...` 与 `go test -count=1 . ./internal/agenthost ./internal/app ./internal/domain/... ./internal/handler ./internal/infra/agent/claudecli ./internal/infra/audit ./internal/infra/environment ./internal/infra/paths ./internal/infra/persistence ./internal/infra/workspace ./internal/service/...` | 全部 `ok` 通过 |
| Go MCP 包测试 | 沙盒内因禁止连接 `127.0.0.1` 回环端口失败；改用 `BypassSandbox: true` 单独执行 `go test -count=1 ./internal/infra/agent/mcp` | `ok audio-ui/internal/infra/agent/mcp 0.441s` |
| Wails TS 绑定生成 | 沙盒内因 `frontend/.bindings-tmp-*` 目录创建报 `Access is denied`；在 `BypassSandbox: true` 下执行 `wails3 generate bindings -ts -i -clean=true` | 通过（334 Packages, 6 Services, 41 Methods, 8 Enums, 49 Models） |
| 前端类型检查 | 沙盒内执行 `npm.cmd --prefix frontend run typecheck` | 通过（0 错误） |
| 前端 ESLint | 沙盒内执行 `npm.cmd --prefix frontend run lint` | 通过（0 error，仅 `usePendingController.tsx` 既有 2 条 warning） |
| 前端设计令牌检查 | 沙盒内执行 `npm.cmd --prefix frontend run check:tokens` | `token check: ok` |
| 前端单测与集成测试 | 沙盒内因写入 `frontend/node_modules/.vite-temp/` 报 `EPERM`；在 `BypassSandbox: true` 下执行 `npm.cmd --prefix frontend run test` | `31 passed (31)`、`287 passed (287)` |
| 前端生产构建 | 修复前基线在 `BypassSandbox: true` 下执行 `npm.cmd --prefix frontend run build`（本次代码审查修复后未重复构建） | 基线通过（`vite v8.3.5` 产出 `frontend/dist`） |
| 离线 Wails 构建与 `--version` | 修复前基线在 `BypassSandbox: true` 下离线执行 `wails3 build` 并验证 `.\bin\audio-ui.exe --version`（本次代码审查修复后未重复构建） | 基线通过（`AudioUI v0.2.0`） |

## 4. 未覆盖项与验收边界

- 未实现 `V1-2`（`MediaArtifactStore` / `tools/ffmpeg` / `RunGuard`）、`V1-3`（`VideoProvider` / Seedance / `secrets.dpapi`）、`V1-4`（多模态具名槽位 Handle UI 与 `image`/`video_gen` 节点卡片）或 `V2～V4`。
- 未启动图形界面窗口、未启动真实 Claude CLI / Agent 会话、未连接外网或外部模型 API。
- 本记录仅证明代码实现与离线门禁自检通过，**不替代用户对 `V1-1` 的评审与验收**。

## 5. PR 代码审查加固修复补充

根据 PR 代码审查意见已完成以下专项加固修复（最终仍待用户按对应 `AC-V-02`、`AC-V-03` 验收）：

- **`SetEdgeSourceVersion` 子树锁对称性**：补齐源版本变更前对下游子树与相关运行锁的对称检查，防止运行中修改导致锁保护不一致。
- **`MultimodalInputSnapshot` 校验与 `CandidateIndex` 冻结**：加固 `MultimodalInputSnapshot` 一致性校验，并在 `Candidate` 作为多模态上游输入时冻结其 `CandidateIndex` 来源绑定。
- **前端多模态占位节点补齐**：为 6 类多模态节点（`storyboard` / `image` / `image_gen` / `audio` / `video_gen` / `video_compose`）补齐前端画布占位节点映射，确保载入 v6 多模态工程时画布可正常展示（完整 `V1-4` 卡片与具名槽位 Handle UI 仍待后续实现）。
