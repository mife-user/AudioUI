import type { KeyboardEvent as ReactKeyboardEvent } from 'react'
import { MarkerType, type Edge, type Node as FlowNode } from '@xyflow/react'
import type { AssetVersionDetail, CandidateSource, Edge as ProjectEdge, GraphMutationReceipt, Node, NodeParams, PendingSummary, RunStartOptions, RunStartResult, ScriptVersionDetail, WorkspaceSnapshot } from '../../bindings/audio-ui/internal/domain/entity'
import { EdgeRole, NodeType, OutputKind, PendingStatus } from '../../bindings/audio-ui/internal/domain/valueobject'
import type { MediaAPI } from '../api/media'
import type { MediaGenAPI } from '../api/mediagen'
import type { TopicCandidateFixture } from './graphApi'
import type { CanvasEdgeData } from './edgeRouting'
import { canvasNodeRects } from './nodeRects'

export const COLLAPSED_NODE_HEIGHT = 56

export type ChildNodeType = 'prompt' | 'agent' | 'script'

export const MULTIMODAL_NODE_TYPES = [
  'storyboard',
  'image',
  'image_gen',
  'audio',
  'video_gen',
  'video_compose',
] as const

export type MultimodalNodeType = (typeof MULTIMODAL_NODE_TYPES)[number]

export type CanvasFlowNodeType = `${Exclude<NodeType, NodeType.$zero>}`

const MULTIMODAL_NODE_TYPE_SET: ReadonlySet<string> = new Set(MULTIMODAL_NODE_TYPES)
const SUPPORTED_NODE_TYPE_SET: ReadonlySet<string> = new Set([
  'topic',
  'candidate',
  'prompt',
  'agent',
  'script',
  ...MULTIMODAL_NODE_TYPES,
])

export function isMultimodalNodeType(type: string | undefined): type is MultimodalNodeType {
  return typeof type === 'string' && MULTIMODAL_NODE_TYPE_SET.has(type)
}

function isDefaultEdgeSlot(edge: Pick<ProjectEdge, 'sourcePort' | 'edgeRole'>): boolean {
  return (edge.sourcePort || 'default') === 'default' && (edge.edgeRole || 'default') === 'default'
}

export const VIDEO_GEN_NAMED_ROLES = [
  EdgeRole.EdgeRolePrompt,
  EdgeRole.EdgeRoleFirstFrame,
  EdgeRole.EdgeRoleLastFrame,
  EdgeRole.EdgeRoleReferenceImage,
] as const

export type VideoGenNamedRole = (typeof VIDEO_GEN_NAMED_ROLES)[number]

const VIDEO_GEN_NAMED_ROLE_SET: ReadonlySet<string> = new Set(VIDEO_GEN_NAMED_ROLES)

export function edgeRoleLabel(role: EdgeRole | string | undefined): string {
  switch (role) {
    case EdgeRole.EdgeRolePrompt: return '提示词'
    case EdgeRole.EdgeRoleFirstFrame: return '首帧'
    case EdgeRole.EdgeRoleLastFrame: return '尾帧'
    case EdgeRole.EdgeRoleReferenceImage: return '参考图'
    case EdgeRole.EdgeRoleReferenceAudio: return '参考音频'
    case EdgeRole.EdgeRoleReferenceVideo: return '参考视频'
    case EdgeRole.EdgeRoleTimelineClip: return '时间线片段'
    case EdgeRole.EdgeRoleAudioTrack: return '音轨'
    default: return '通用输入'
  }
}

export function videoGenSlotHandleId(role: EdgeRole | string | undefined): string {
  if (role && VIDEO_GEN_NAMED_ROLE_SET.has(role)) {
    return `video_gen-slot-${role}`
  }
  return 'video_gen-input'
}

export function targetHandleIdForEdge(target: Node, edgeRole?: EdgeRole | string): string | null {
  if (target.type === 'video_gen') {
    return videoGenSlotHandleId(edgeRole)
  }
  return inputHandleId(target)
}

export function parseTargetHandleRole(targetType: Node['type'], handleId: string | null | undefined): EdgeRole {
  if (targetType === 'video_gen' && handleId?.startsWith('video_gen-slot-')) {
    const role = handleId.slice('video_gen-slot-'.length)
    if (VIDEO_GEN_NAMED_ROLE_SET.has(role)) {
      return role as EdgeRole
    }
  }
  return EdgeRole.EdgeRoleDefault
}

export type IncomingSlotEdgeSummary = {
  edgeId: string
  sourceNodeId: string
  sourceTitle: string
  sourceType: Node['type']
  edgeRole: EdgeRole
  sourceVersion: number
  sourceOutputCount: number
}

export type TopicCandidateOption = {
  nodeId: string
  round: number
  artifactId: string
  index: number
  runId: string
}

export type RunInputOption = {
  edgeId: string
  sourceNodeId: string
  sourceType: Node['type']
  title: string
  role: 'task' | 'candidate' | 'artifact' | 'unsupported'
  taskReady: boolean
}

export type CanvasNodeData = {
  node: Node
  runningLocked: boolean
  pathHighlighted: boolean
  hasInputs: boolean
  topicCandidates: TopicCandidateOption[]
  candidates: TopicCandidateFixture[]
  candidate?: TopicCandidateFixture
  candidateError?: string
  candidateLoading?: boolean
  outputScript?: Node
  outputScripts?: Node[]
  outputAmbiguous?: boolean
  mutationsDisabled: boolean
  paramsEditingDisabled?: boolean
  projectId?: string
  runStatus?: string
  pendingCount?: number
  pendingResultIds?: string[]
  pendingOutputCount?: number
  pendingOutputIds?: string[]
  globalRunBusy?: boolean
  runSubmitting?: boolean
  runInputs?: RunInputOption[]
  incomingSlotEdges?: IncomingSlotEdgeSummary[]
  mediaAPI?: MediaAPI
  mediaGenAPI?: MediaGenAPI
  onUpdateTopicParams?: (nodeId: string, title: string, params: NodeParams, projectId: string) => Promise<boolean | void>
  onUpdateNodeParams?: (nodeId: string, title: string, params: NodeParams, projectId: string) => Promise<boolean | void>
  onStartRun?: (nodeId: string, projectId: string, options?: RunStartOptions) => Promise<RunStartResult>
  onGetScriptVersion?: (nodeId: string, version: number, projectId: string) => Promise<ScriptVersionDetail>
  onGetNodeAssetVersion?: (nodeId: string, version: number, projectId: string) => Promise<AssetVersionDetail>
  onRegisterPromptFlush?: (nodeId: string, projectId: string, flush: () => Promise<boolean>) => () => void
  onRegisterTopicFlush?: (nodeId: string, projectId: string, flush: () => Promise<boolean>) => () => void
  onRegisterNodeDraftFlush?: (nodeId: string, projectId: string, flush: () => Promise<boolean>) => () => void
  onFlushUpstreamPrompts?: (targetNodeId: string, projectId: string) => Promise<boolean>
  onSyncGraphReceipt?: (receipt: GraphMutationReceipt, label: string, focusNodeId?: string) => Promise<boolean>
  onNodeHandlesMeasured?: (nodeId: string, layoutKey: string, projectId: string) => void
  onSetNodeLayout?: (nodeId: string, width: number, height: number) => void
  onSetNodeCollapsed?: (nodeId: string, collapsed: boolean) => void
  onLocateNode?: (nodeId: string) => void
  onAddChild: (nodeId: string, type: ChildNodeType) => void
}

export type CanvasFlowNode = FlowNode<CanvasNodeData, CanvasFlowNodeType>

export function deriveHighlightedPath(snapshot: WorkspaceSnapshot): Set<string> {
  const activeNodeId = snapshot.project?.activeNodeId
  if (!activeNodeId) return new Set()
  const path = snapshot.nodePaths?.[activeNodeId]
  if (path?.length) return new Set(path)
  const leaf = (snapshot.chains ?? []).find((item) => item.tailNodeId === activeNodeId && item.ambiguous)
  return new Set(leaf?.nodeIds?.length ? leaf.nodeIds : [activeNodeId])
}

type CanvasCallbacks = {
  paramsEditingDisabled?: boolean
  runSubmittingNodeId?: string
  runSubmittingInputNodeIDs?: string[]
  candidateErrors?: Record<string, string>
  candidateLoading?: Record<string, boolean>
  mediaAPI?: MediaAPI
  mediaGenAPI?: MediaGenAPI
  onUpdateTopicParams?: CanvasNodeData['onUpdateTopicParams']
  onUpdateNodeParams?: CanvasNodeData['onUpdateNodeParams']
  onStartRun?: CanvasNodeData['onStartRun']
  onGetScriptVersion?: CanvasNodeData['onGetScriptVersion']
  onGetNodeAssetVersion?: CanvasNodeData['onGetNodeAssetVersion']
  onRegisterPromptFlush?: CanvasNodeData['onRegisterPromptFlush']
  onRegisterTopicFlush?: CanvasNodeData['onRegisterTopicFlush']
  onRegisterNodeDraftFlush?: CanvasNodeData['onRegisterNodeDraftFlush']
  onFlushUpstreamPrompts?: CanvasNodeData['onFlushUpstreamPrompts']
  onSyncGraphReceipt?: CanvasNodeData['onSyncGraphReceipt']
  onNodeHandlesMeasured?: CanvasNodeData['onNodeHandlesMeasured']
  onSetNodeLayout?: CanvasNodeData['onSetNodeLayout']
  onSetNodeCollapsed?: CanvasNodeData['onSetNodeCollapsed']
  onLocateNode?: CanvasNodeData['onLocateNode']
  reconnectDropTarget?: { nodeId: string; valid: boolean }
}

export function candidateForNode(candidates: TopicCandidateFixture[] | undefined, nodeId: string | undefined): TopicCandidateFixture | undefined {
  if (!nodeId) return undefined
  return candidates?.find((candidate) => candidate.nodeId === nodeId)
}

export function inputHandleId(node: Node): string | null {
  return SUPPORTED_NODE_TYPE_SET.has(node.type) ? `${node.type}-input` : null
}

export function outputHandleId(node: Node): string | null {
  return SUPPORTED_NODE_TYPE_SET.has(node.type) ? `${node.type}-output` : null
}

function edgeSourceHandle(edge: ProjectEdge, parent: Node, child: Node): string | null {
  if (edge.kind === 'candidate_source') {
    if (parent.type !== 'topic' || child.type !== 'candidate' || !child.candidateSource) return null
    return `topic-candidate-${child.id}`
  }
  return outputHandleId(parent)
}

export function pendingOwnerNodeId(pending: PendingSummary, nodes: Node[]): string | null {
  const byId = new Map(nodes.map((node) => [node.id, node]))
  const source = byId.get(pending.nodeId)
  if (pending.kind === OutputKind.OutputKindTopics) return source?.type === 'topic' ? source.id : null
  if (pending.kind === OutputKind.OutputKindScript) {
    const targetId = pending.resultNodeId || (pending.outputBinding?.bound ? pending.outputBinding.nodeId : '')
    const target = targetId ? byId.get(targetId) : undefined
    if (target?.type === 'script') return target.id
    return source?.type === 'agent' ? source.id : null
  }
  return source?.type === 'topic' || source?.type === 'agent' ? source.id : null
}

export function nodeHandleLayoutKey(type: CanvasFlowNode['type'], data: CanvasNodeData): string {
  if (type === 'topic') {
    return JSON.stringify({
      type,
      collapsed: Boolean(data.node.collapsed),
      candidates: data.topicCandidates.map((source) => {
        const candidate = candidateForNode(data.candidates, source.nodeId)
        return { ...source, title: candidate?.title ?? '' }
      }),
    })
  }
  if (type === 'candidate') {
    return JSON.stringify({
      type,
      collapsed: Boolean(data.node.collapsed),
      sourceRound: data.node.candidateSource?.round,
      sourceRunId: data.node.candidateSource?.runId,
      sourceArtifactId: data.node.candidateSource?.artifactId,
      sourceIndex: data.node.candidateSource?.index,
      title: data.candidate?.title ?? data.node.title,
      angle: data.candidate?.angle ?? '',
      hook: data.candidate?.hook ?? '',
    })
  }
  if (type === 'script') {
    return JSON.stringify({ type, collapsed: Boolean(data.node.collapsed), versions: data.node.scriptVersions ?? [] })
  }
  if (isMultimodalNodeType(type)) {
    return JSON.stringify({
      type,
      collapsed: Boolean(data.node.collapsed),
      assetVersions: data.node.assetVersions ?? [],
    })
  }
  return JSON.stringify({ type, collapsed: Boolean(data.node.collapsed) })
}

type CanvasEdgeActions = {
  projectId: string
  mutationsDisabled: boolean
  scriptVersionSavingEdgeIDs: ReadonlySet<string>
  onReconnectTarget: (projectId: string, edge: ProjectEdge, targetNodeId: string, targetHandleId?: string | null) => void
  onReconnectHoverTarget: (targetNodeId: string | null, valid: boolean) => void
  onOpenRelation: (edgeId: string, anchor: Element) => void
}

export function buildFlowEdges(
  nodes: CanvasFlowNode[],
  projectEdges: ProjectEdge[],
  measuredHandleLayouts?: Record<string, string>,
  actions?: CanvasEdgeActions,
): Edge<CanvasEdgeData, 'workspace'>[] {
  const byId = new Map(nodes.map((node) => [node.id, node]))
  const obstacles = canvasNodeRects(nodes)
  const reconnectSlots = new Map<string, number>()
  if (actions && !actions.mutationsDisabled) {
    const incoming = new Map<string, ProjectEdge[]>()
    for (const edge of projectEdges) {
      if (edge.kind !== 'connection' || actions.scriptVersionSavingEdgeIDs.has(edge.id)) continue
      const source = byId.get(edge.sourceNodeId)
      const target = byId.get(edge.targetNodeId)
      if (!source || !target || source.data.runningLocked || target.data.runningLocked) continue
      const targetHandle = targetHandleIdForEdge(target.data.node, edge.edgeRole) ?? ''
      const slotGroupKey = `${edge.targetNodeId}:${targetHandle}`
      const edges = incoming.get(slotGroupKey) ?? []
      edges.push(edge)
      incoming.set(slotGroupKey, edges)
    }
    for (const edges of incoming.values()) {
      edges.sort((left, right) => left.id.localeCompare(right.id))
      edges.forEach((edge, index) => reconnectSlots.set(edge.id, index - (edges.length - 1) / 2))
    }
  }
  const reconnectableTargetIds = (edge: ProjectEdge) => nodes
    .filter((node) => node.id !== edge.sourceNodeId && node.id !== edge.targetNodeId
      && !node.data.runningLocked && !node.data.mutationsDisabled)
    .map((node) => node.id)
  return projectEdges.flatMap((edge) => {
    const parentFlowNode = byId.get(edge.sourceNodeId)
    const childFlowNode = byId.get(edge.targetNodeId)
    if (!parentFlowNode || !childFlowNode) return []
    const child = childFlowNode.data.node
    const sourceHandle = edgeSourceHandle(edge, parentFlowNode.data.node, child)
    const targetHandle = targetHandleIdForEdge(child, edge.edgeRole)
    if (!sourceHandle || !targetHandle) return []
    if (measuredHandleLayouts && (
      measuredHandleLayouts[parentFlowNode.id] !== nodeHandleLayoutKey(parentFlowNode.type, parentFlowNode.data)
      || measuredHandleLayouts[childFlowNode.id] !== nodeHandleLayoutKey(childFlowNode.type, childFlowNode.data)
    )) return []
    const highlightedEdge = parentFlowNode.data.pathHighlighted && childFlowNode.data.pathHighlighted
    const runningLockedEdge = parentFlowNode.data.runningLocked && childFlowNode.data.runningLocked
    const reconnectSlot = reconnectSlots.get(edge.id)
    const reconnectable = reconnectSlot !== undefined
    const className = [
      'workspace-edge',
      highlightedEdge && 'workspace-edge-highlighted',
      runningLockedEdge && 'workspace-edge-running-locked',
      reconnectable && 'workspace-edge-reconnectable',
    ].filter(Boolean).join(' ')
    const onKeyDown = actions ? (event: ReactKeyboardEvent<SVGGElement>) => {
      if (event.key !== 'Enter' && event.key !== ' ') return
      event.preventDefault()
      actions.onOpenRelation(edge.id, event.currentTarget)
    } : undefined
    return [{
      id: edge.id,
      source: parentFlowNode.id,
      sourceHandle,
      target: childFlowNode.id,
      targetHandle,
      type: 'workspace',
      selectable: false,
      focusable: true,
      ariaRole: 'button',
      ariaLabel: `查看连接操作：${parentFlowNode.data.node.title} 到 ${child.title}`,
      domAttributes: onKeyDown ? { onKeyDown } : undefined,
      interactionWidth: 20,
      className,
      markerEnd: {
        type: MarkerType.ArrowClosed,
        color: runningLockedEdge ? 'var(--warn)' : highlightedEdge ? 'var(--accent)' : 'var(--edge)',
      },
      data: {
        sourceNodeId: parentFlowNode.id,
        targetNodeId: childFlowNode.id,
        targetHandleId: targetHandle,
        allowSameNodeSlotReconnect: reconnectable && child.type === 'video_gen',
        obstacles,
        projectId: actions?.projectId ?? '',
        edge: { ...edge },
        reconnectable,
        reconnectSlot: reconnectSlot ?? 0,
        reconnectableTargetIds: reconnectable ? reconnectableTargetIds(edge) : [],
        onReconnectTarget: actions?.onReconnectTarget,
        onReconnectHoverTarget: actions?.onReconnectHoverTarget,
        onOpenRelation: actions?.onOpenRelation,
      },
    }]
  })
}

export function buildFlowModel(
  snapshot: WorkspaceSnapshot,
  onAddChild: CanvasNodeData['onAddChild'],
  candidateFixtures: Record<string, TopicCandidateFixture[]> = {},
  mutationsDisabled = false,
  callbacks: CanvasCallbacks = {},
): { nodes: CanvasFlowNode[]; edges: Edge[] } {
  const locked = new Set(snapshot.lockedNodeIds ?? [])
  const submittingNodeId = callbacks.runSubmittingNodeId
  if (submittingNodeId) {
    locked.add(submittingNodeId)
    for (const nodeId of callbacks.runSubmittingInputNodeIDs ?? []) locked.add(nodeId)
    for (const nodeId of snapshot.nodePaths?.[submittingNodeId] ?? []) locked.add(nodeId)
  }
  const highlighted = deriveHighlightedPath(snapshot)
  const projectNodes = snapshot.nodes ?? []
  const projectEdges = snapshot.edges ?? []
  const projectNodeById = new Map(projectNodes.map((node) => [node.id, node]))
  const projectId = snapshot.project?.id ?? ''
  const topicCandidatesById = new Map<string, TopicCandidateOption[]>()
  const incomingCount = new Map<string, number>()
  const scriptsByAgent = new Map<string, Node[]>()
  const defaultScriptEdgeCountByAgent = new Map<string, number>()
  const runInputsByAgent = new Map<string, RunInputOption[]>()
  const incomingSlotEdgesByNode = new Map<string, IncomingSlotEdgeSummary[]>()
  for (const edge of projectEdges) {
    incomingCount.set(edge.targetNodeId, (incomingCount.get(edge.targetNodeId) ?? 0) + 1)
    const sourceNode = projectNodeById.get(edge.sourceNodeId)
    const targetNode = projectNodeById.get(edge.targetNodeId)
    if (edge.kind === 'connection' && sourceNode && targetNode) {
      const sourceOutputCount = sourceNode.type === 'script'
        ? (sourceNode.scriptVersions?.length ?? 0)
        : isMultimodalNodeType(sourceNode.type)
          ? (sourceNode.assetVersions?.length ?? 0)
          : 0
      const list = incomingSlotEdgesByNode.get(targetNode.id) ?? []
      list.push({
        edgeId: edge.id,
        sourceNodeId: sourceNode.id,
        sourceTitle: sourceNode.title,
        sourceType: sourceNode.type,
        edgeRole: (edge.edgeRole || EdgeRole.EdgeRoleDefault) as EdgeRole,
        sourceVersion: edge.sourceVersion ?? 0,
        sourceOutputCount,
      })
      incomingSlotEdgesByNode.set(targetNode.id, list)
    }
    if (edge.kind === 'connection' && isDefaultEdgeSlot(edge) && targetNode?.type === 'agent' && sourceNode) {
      let role: RunInputOption['role'] = 'unsupported'
      if (sourceNode.type === 'prompt') role = 'task'
      else if (sourceNode.type === 'candidate') role = 'candidate'
      else if (sourceNode.type === 'script') role = 'artifact'
      const inputs = runInputsByAgent.get(targetNode.id) ?? []
      inputs.push({
        edgeId: edge.id, sourceNodeId: sourceNode.id, sourceType: sourceNode.type,
        title: sourceNode.title, role,
        taskReady: role === 'task' && Boolean(sourceNode.params?.instruction?.trim()),
      })
      runInputsByAgent.set(targetNode.id, inputs)
    }
    if (edge.kind === 'candidate_source' && sourceNode?.type === 'topic'
      && targetNode?.type === 'candidate' && targetNode.candidateSource?.topicNodeId === sourceNode.id) {
      const source = targetNode.candidateSource
      const candidates = topicCandidatesById.get(sourceNode.id) ?? []
      candidates.push({
        nodeId: targetNode.id,
        round: source.round,
        artifactId: source.artifactId,
        index: source.index,
        runId: source.runId,
      })
      topicCandidatesById.set(sourceNode.id, candidates)
    }
    if (sourceNode?.type === 'agent' && targetNode?.type === 'script') {
      const scripts = scriptsByAgent.get(sourceNode.id) ?? []
      if (!scripts.some((item) => item.id === targetNode.id)) {
        scripts.push(targetNode)
      }
      scriptsByAgent.set(sourceNode.id, scripts)
      if (isDefaultEdgeSlot(edge)) {
        defaultScriptEdgeCountByAgent.set(sourceNode.id, (defaultScriptEdgeCountByAgent.get(sourceNode.id) ?? 0) + 1)
      }
    }
  }
  for (const candidates of topicCandidatesById.values()) {
    candidates.sort((left, right) => left.round - right.round || left.index - right.index || left.nodeId.localeCompare(right.nodeId))
  }
  const outputForAgent = (id: string): Node | undefined => {
    const scripts = scriptsByAgent.get(id) ?? []
    return scripts.length === 1
      && defaultScriptEdgeCountByAgent.get(id) === 1
      && incomingCount.get(scripts[0].id) === 1
      ? scripts[0]
      : undefined
  }
  if (submittingNodeId && projectNodeById.get(submittingNodeId)?.type === 'agent') {
    const outputScript = outputForAgent(submittingNodeId)
    if (outputScript) locked.add(outputScript.id)
  }

  const latestRunByNode = new Map<string, { status: string; startedAt: string }>()
  for (const run of snapshot.runs ?? []) {
    const previous = latestRunByNode.get(run.nodeId)
    const startedAt = run.startedAt ?? ''
    if (!previous || startedAt >= previous.startedAt) latestRunByNode.set(run.nodeId, { status: run.status, startedAt })
  }
  const pendingCountByNode = new Map<string, number>()
  const pendingResultIdsByNode = new Map<string, string[]>()
  const pendingOutputIdsByScript = new Map<string, string[]>()
  for (const pending of snapshot.pending ?? []) {
    if (pending.status !== PendingStatus.PendingPending && pending.status !== PendingStatus.PendingInvalid) continue
    const ownerId = pendingOwnerNodeId(pending, projectNodes)
    if (!ownerId) continue
    const ids = pendingResultIdsByNode.get(ownerId) ?? []
    ids.push(pending.id)
    pendingResultIdsByNode.set(ownerId, ids)
    pendingCountByNode.set(ownerId, ids.length)
    if (pending.kind === OutputKind.OutputKindScript && projectNodeById.get(ownerId)?.type === 'script') {
      pendingOutputIdsByScript.set(ownerId, ids)
    }
  }
  const globalRunBusy = Boolean(callbacks.runSubmittingNodeId)
    || (snapshot.runs ?? []).some((run) => run.status === 'starting' || run.status === 'running')
  const nodes: CanvasFlowNode[] = projectNodes.map((node) => {
    const source: CandidateSource | null | undefined = node.candidateSource
    const candidateTopicId = source?.topicNodeId ?? ''
    return {
      id: node.id,
      type: node.type as CanvasFlowNode['type'],
      className: callbacks.reconnectDropTarget?.nodeId === node.id
        ? callbacks.reconnectDropTarget.valid ? 'canvas-reconnect-drop-valid' : 'canvas-reconnect-drop-invalid'
        : undefined,
      dragHandle: '.canvas-node-head',
      position: { x: node.position.x, y: node.position.y },
      style: { width: node.size.width, height: node.collapsed ? COLLAPSED_NODE_HEIGHT : node.size.height },
      selected: node.id === snapshot.project?.activeNodeId,
      data: {
        node,
        runningLocked: locked.has(node.id),
        pathHighlighted: highlighted.has(node.id),
        hasInputs: (incomingCount.get(node.id) ?? 0) > 0,
        topicCandidates: topicCandidatesById.get(node.id) ?? [],
        candidates: candidateFixtures[node.id] ?? [],
        candidate: source ? candidateForNode(candidateFixtures[candidateTopicId], node.id) : undefined,
        candidateError: candidateTopicId ? callbacks.candidateErrors?.[candidateTopicId] : callbacks.candidateErrors?.[node.id],
        candidateLoading: candidateTopicId ? callbacks.candidateLoading?.[candidateTopicId] : callbacks.candidateLoading?.[node.id] ?? false,
        outputScript: node.type === 'agent' ? outputForAgent(node.id) : undefined,
        outputScripts: node.type === 'agent' ? scriptsByAgent.get(node.id) ?? [] : undefined,
        outputAmbiguous: node.type === 'agent' && (scriptsByAgent.get(node.id)?.length ?? 0) > 0 && !outputForAgent(node.id),
        runInputs: node.type === 'agent' ? runInputsByAgent.get(node.id) ?? [] : undefined,
        incomingSlotEdges: incomingSlotEdgesByNode.get(node.id) ?? [],
        mediaAPI: callbacks.mediaAPI,
        mediaGenAPI: callbacks.mediaGenAPI,
        mutationsDisabled,
        paramsEditingDisabled: callbacks.paramsEditingDisabled ?? mutationsDisabled,
        projectId,
        runStatus: latestRunByNode.get(node.id)?.status,
        pendingCount: pendingCountByNode.get(node.id) ?? 0,
        pendingResultIds: pendingResultIdsByNode.get(node.id) ?? [],
        pendingOutputCount: pendingOutputIdsByScript.get(node.id)?.length ?? 0,
        pendingOutputIds: pendingOutputIdsByScript.get(node.id) ?? [],
        globalRunBusy,
        runSubmitting: callbacks.runSubmittingNodeId === node.id,
        onUpdateTopicParams: callbacks.onUpdateTopicParams,
        onUpdateNodeParams: callbacks.onUpdateNodeParams,
        onStartRun: callbacks.onStartRun,
        onGetScriptVersion: callbacks.onGetScriptVersion,
        onGetNodeAssetVersion: callbacks.onGetNodeAssetVersion,
        onRegisterPromptFlush: callbacks.onRegisterPromptFlush,
        onRegisterTopicFlush: callbacks.onRegisterTopicFlush,
        onRegisterNodeDraftFlush: callbacks.onRegisterNodeDraftFlush,
        onFlushUpstreamPrompts: callbacks.onFlushUpstreamPrompts,
        onSyncGraphReceipt: callbacks.onSyncGraphReceipt,
        onNodeHandlesMeasured: callbacks.onNodeHandlesMeasured,
        onSetNodeLayout: callbacks.onSetNodeLayout,
        onSetNodeCollapsed: callbacks.onSetNodeCollapsed,
        onLocateNode: callbacks.onLocateNode,
        onAddChild,
      },
    }
  })

  const edges = buildFlowEdges(nodes, projectEdges)
  return { nodes, edges }
}

export function nodeMap(nodes: Node[]): Map<string, Node> {
  return new Map(nodes.map((node) => [node.id, node]))
}
