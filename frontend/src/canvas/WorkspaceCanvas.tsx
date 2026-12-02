import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent as ReactMouseEvent } from 'react'
import {
  applyNodeChanges,
  Background,
  BackgroundVariant,
  Controls,
  Panel,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  type Connection,
  type Edge,
  type NodeChange,
  type NodeMouseHandler,
} from '@xyflow/react'
import type { GraphMutationReceipt, Node, NodeParams, RunStartOptions, RunStartResult, WorkspaceSnapshot } from '../../bindings/audio-ui/internal/domain/entity'
import { mediaAPI as defaultMediaAPI, type MediaAPI } from '../api/media'
import { mediaGenAPI as defaultMediaGenAPI, type MediaGenAPI } from '../api/mediagen'
import { startRun as startRunAPI } from '../api/runs'
import { graphAPI, type GraphAPI, type TopicCandidateFixture } from './graphApi'
import { useCanvasNodeLayout } from './useCanvasNodeLayout'
import { useCanvasMutationSync } from './useCanvasMutationSync'
import { useCanvasRelations } from './useCanvasRelations'
import { CanvasEdgeRelationPopover, CanvasDisconnectConfirmation } from './CanvasRelationControls'
import { useTopicCandidates } from './useTopicCandidates'
import { allocateNodePosition, NODE_LAYOUT_GAP } from './nodePosition'
import { buildFlowEdges, buildFlowModel, nodeMap, type CanvasFlowNode, type ChildNodeType } from './flowModel'
import { type NodeLocator } from '../hooks/runRequests'
import { CanvasEdge } from './CanvasEdge'
import { CanvasConnectionLine } from './CanvasConnectionLine'
import { CandidateNode } from './CandidateNode'
import { CanvasContextMenu, type CanvasCreateType } from './CanvasContextMenu'
import { ChainQuickBar } from './ChainQuickBar'
import { AgentNode } from './AgentNode'
import { AudioNode } from './AudioNode'
import { ImageNode } from './ImageNode'
import { MultimodalPlaceholderNode } from './MultimodalPlaceholderNode'
import { ScriptNode } from './ScriptNode'
import { PromptNode } from './PromptNode'
import { TopicNode } from './TopicNode'
import { VideoGenNode } from './VideoGenNode'

const nodeTypes = {
  topic: TopicNode,
  candidate: CandidateNode,
  prompt: PromptNode,
  agent: AgentNode,
  script: ScriptNode,
  storyboard: MultimodalPlaceholderNode,
  image: ImageNode,
  image_gen: MultimodalPlaceholderNode,
  audio: AudioNode,
  video_gen: VideoGenNode,
  video_compose: MultimodalPlaceholderNode,
}
const edgeTypes = { workspace: CanvasEdge }
const EMPTY_HANDLE_LAYOUTS: Record<string, string> = {}

function scheduleFrame(callback: FrameRequestCallback): number {
  if (typeof window.requestAnimationFrame === 'function') return window.requestAnimationFrame(callback)
  return window.setTimeout(() => callback(Date.now()), 0)
}

function cancelScheduledFrame(handle: number): void {
  if (typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(handle)
  else window.clearTimeout(handle)
}

type Props = {
  snapshot: WorkspaceSnapshot
  onSelectNode: (id: string) => Promise<void>
  onGraphMutation?: (receipt: GraphMutationReceipt) => void | Promise<void>
  onRegisterDraftFlush?: (flush: (projectId: string) => Promise<boolean>) => () => void
  onRegisterNodeLocator?: (locator: NodeLocator) => () => void
  api?: GraphAPI
  media?: MediaAPI
  mediaGen?: MediaGenAPI
  candidateFixtures?: Record<string, TopicCandidateFixture[]>
  onStartRun?: (nodeId: string, projectId: string, options?: RunStartOptions) => Promise<RunStartResult>
  workspaceSyncError?: { message: string; retry: () => void }
}

type MeasuredHandleState = {
  projectId: string
  byNode: Record<string, string>
}

type RegisteredFlush = {
  projectId: string
  flush: () => Promise<boolean>
}

type CreateMenuState = {
  screenPosition: { x: number; y: number }
  flowPosition: { x: number; y: number }
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

function CanvasBody({ snapshot, onSelectNode, onGraphMutation, onRegisterDraftFlush, onRegisterNodeLocator, api, media, mediaGen, candidateFixtures, onStartRun, workspaceSyncError }: Props & { api: GraphAPI; media: MediaAPI; mediaGen: MediaGenAPI }) {
  const projectId = snapshot.project?.id ?? ''
  const graphNodes = snapshot.nodes ?? []
  const [measuredHandleState, setMeasuredHandleState] = useState<MeasuredHandleState>({ projectId: '', byNode: {} })
  const currentProjectId = useRef(projectId)
  currentProjectId.current = projectId
  const snapshotRef = useRef(snapshot)
  snapshotRef.current = snapshot
  const { candidates: candidateMap, errors: candidateErrors, loading: candidateLoading } = useTopicCandidates({
    projectId,
    projectRevision: snapshot.project?.revision ?? 0,
    nodes: snapshot.nodes ?? undefined,
    api,
    fixtures: candidateFixtures,
  })
  const onNodeHandlesMeasured = useCallback((nodeId: string, layoutKey: string, ownerProjectId: string) => {
    if (!ownerProjectId || currentProjectId.current !== ownerProjectId) return
    setMeasuredHandleState((current) => {
      const byNode = current.projectId === ownerProjectId ? current.byNode : {}
      if (byNode[nodeId] === layoutKey) return current
      return { projectId: ownerProjectId, byNode: { ...byNode, [nodeId]: layoutKey } }
    })
  }, [])
  const registerPromptFlush = useCallback((nodeId: string, ownerProjectId: string, flush: () => Promise<boolean>) => {
    const entry = { projectId: ownerProjectId, flush }
    promptFlushers.current.set(nodeId, entry)
    return () => {
      if (promptFlushers.current.get(nodeId) === entry) promptFlushers.current.delete(nodeId)
    }
  }, [])
  const registerTopicFlush = useCallback((nodeId: string, ownerProjectId: string, flush: () => Promise<boolean>) => {
    const entry = { projectId: ownerProjectId, flush }
    topicFlushers.current.set(nodeId, entry)
    return () => {
      if (topicFlushers.current.get(nodeId) === entry) topicFlushers.current.delete(nodeId)
    }
  }, [])
  const registerNodeDraftFlush = useCallback((nodeId: string, ownerProjectId: string, flush: () => Promise<boolean>) => {
    const entry = { projectId: ownerProjectId, flush }
    nodeDraftFlushers.current.set(nodeId, entry)
    return () => {
      if (nodeDraftFlushers.current.get(nodeId) === entry) nodeDraftFlushers.current.delete(nodeId)
    }
  }, [])
  const measuredHandleLayouts = measuredHandleState.projectId === projectId
    ? measuredHandleState.byNode
    : EMPTY_HANDLE_LAYOUTS
  const snapshotNodeCount = useRef(snapshot.nodes?.length ?? 0)
  snapshotNodeCount.current = snapshot.nodes?.length ?? 0
  const flow = useReactFlow<CanvasFlowNode>()
  const flowRef = useRef(flow)
  flowRef.current = flow
  const getFlowNode = useCallback((nodeId: string) => flowRef.current.getNode(nodeId), [])
  const flowRoot = useRef<HTMLDivElement>(null)
  const initialFit = useRef({ projectId: '', shouldFit: false, done: false })
  const createRequestId = useRef(0)
  const [nodes, setNodes] = useState<CanvasFlowNode[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [paramsSaveCount, setParamsSaveCount] = useState(0)
  const [runSubmittingNodeId, setRunSubmittingNodeId] = useState('')
  const [runSubmittingInputNodeIDs, setRunSubmittingInputNodeIDs] = useState<string[]>([])
  const paramsSaveQueue = useRef(Promise.resolve())
  const [pendingFocusNodeId, setPendingFocusNodeId] = useState('')
  const mutationSync = useCanvasMutationSync({
    projectId,
    projectRevision: snapshot.project?.revision ?? 0,
    currentProjectId,
    onGraphMutation,
    setError,
    setPendingFocusNodeId,
  })
  const { pendingSync, pendingSyncRef, syncMutation, retryPendingSync } = mutationSync
  const [createMenu, setCreateMenu] = useState<CreateMenuState | null>(null)
  const createInFlight = useRef(false)
  const runStartInFlight = useRef(false)
  const runRequestSequence = useRef(0)
  const mutationBlockedRef = useRef(false)
  const relations = useCanvasRelations({ projectId, currentProjectId, snapshotRef, flowRoot, api, mutationBlockedRef, runStartInFlight, syncMutation, setError })
  const {
    connectSubmitting,
    scriptVersionSavingEdgeIDs,
    confirmIntent,
    relationPopover,
    reconnectDropTarget,
    relationPopoverRef,
    relationCloseRef,
    confirmCancelRef,
    openEdgeRelationFromKeyboard,
    closeEdgeRelation,
    openConnectionRelation,
    updateEdgeScriptVersion,
    handleReconnectHoverTarget,
    reconnectTarget,
    submitConnection,
    requestConnectionEdit,
    dismissConfirmation,
    submitConnectionEdit,
  } = relations
  const promptFlushers = useRef(new Map<string, RegisteredFlush>())
  const topicFlushers = useRef(new Map<string, RegisteredFlush>())
  const nodeDraftFlushers = useRef(new Map<string, RegisteredFlush>())
  const hasActiveRun = (snapshot.runs ?? []).some((run) => run.status === 'starting' || run.status === 'running')
  const globalRunBusy = hasActiveRun || Boolean(runSubmittingNodeId)
  const globalRunBusyRef = useRef(globalRunBusy)
  globalRunBusyRef.current = globalRunBusy
  const paramsEditingDisabled = busy || connectSubmitting || pendingSync !== null
  const mutationBlocked = paramsEditingDisabled || paramsSaveCount > 0
  mutationBlockedRef.current = mutationBlocked
  const runStartBlockedRef = useRef(busy || connectSubmitting || pendingSync !== null)
  runStartBlockedRef.current = busy || connectSubmitting || pendingSync !== null
  const locateNode = useCallback((nodeId: string) => {
    if (currentProjectId.current !== projectId || !flowRef.current.getNode(nodeId)) return false
    setError('')
    void onSelectNode(nodeId).catch((failure) => {
      if (currentProjectId.current === projectId) setError(`保存节点选择失败：${errorMessage(failure)}`)
    })
    void flowRef.current.fitView({ nodes: [{ id: nodeId }], padding: 0.35, duration: 180 })
    return true
  }, [onSelectNode, projectId])
  useEffect(() => onRegisterNodeLocator?.(locateNode), [locateNode, onRegisterNodeLocator])

  const flushWorkspaceDrafts = useCallback(async (ownerProjectId: string) => {
    if (currentProjectId.current !== ownerProjectId) throw new Error('PROJECT_CHANGED: 工程已切换，未保存旧工程草稿。')
    if (busy || connectSubmitting) throw new Error('当前工程操作仍在提交，请等待完成后再切换。')

    if (!await retryPendingSync(ownerProjectId)) return false
    for (const node of graphNodes) {
      const registry = node.type === 'prompt'
        ? promptFlushers.current
        : node.type === 'topic'
          ? topicFlushers.current
          : nodeDraftFlushers.current
      const registered = registry.get(node.id)
      if (!registered || registered.projectId !== ownerProjectId) continue
      if (!await registered.flush()) return false
    }
    if (currentProjectId.current !== ownerProjectId) return false
    return await retryPendingSync(ownerProjectId)
  }, [busy, connectSubmitting, currentProjectId, graphNodes, retryPendingSync])

  const flushUpstreamPromptsForNode = useCallback(async (targetNodeId: string, ownerProjectId: string) => {
    if (currentProjectId.current !== ownerProjectId) throw new Error('PROJECT_CHANGED: 工程已切换，已取消参数保存。')
    const current = snapshotRef.current
    const nodeById = new Map((current.nodes ?? []).map((node) => [node.id, node]))
    for (const edge of current.edges ?? []) {
      if (edge.kind !== 'connection' || edge.targetNodeId !== targetNodeId) continue
      if (nodeById.get(edge.sourceNodeId)?.type !== 'prompt') continue
      const registered = promptFlushers.current.get(edge.sourceNodeId)
      if (!registered || registered.projectId !== ownerProjectId) continue
      if (!await registered.flush()) return false
    }
    return currentProjectId.current === ownerProjectId
  }, [])

  useEffect(() => onRegisterDraftFlush?.(flushWorkspaceDrafts), [flushWorkspaceDrafts, onRegisterDraftFlush])

  const layout = useCanvasNodeLayout({ projectId, graphNodes, api, setNodes, currentProjectId, mutationBlockedRef, syncMutation, setError, getFlowNode })
  const { applyNodeLayout, applyNodeCollapsed, handleNodeChanges, reconcileSnapshotNodes } = layout

  const selectCreatedNode = useCallback(async (nodeId: string) => {
    if (currentProjectId.current !== projectId) return
    try {
      await onSelectNode(nodeId)
    } catch (failure) {
      if (currentProjectId.current === projectId) setError(`节点已创建，但选中失败：${errorMessage(failure)}`)
    }
  }, [onSelectNode, projectId])

  const createNode = useCallback(async (type: Exclude<CanvasCreateType, 'topic'>, parentId: string, position: Node['position'], selectAfterSync = false) => {
    if (mutationBlockedRef.current || createInFlight.current) return
    createInFlight.current = true
    const requestId = ++createRequestId.current
    const labelMap: Record<Exclude<CanvasCreateType, 'topic'>, string> = {
      prompt: '提示词',
      agent: 'Agent',
      script: 'Script',
      image: '图像',
      video_gen: '视频生成',
      audio: '配音',
    }
    const titleMap: Record<Exclude<CanvasCreateType, 'topic'>, string> = {
      prompt: '新提示词',
      agent: '新 Agent',
      script: '新脚本',
      image: '新图像',
      video_gen: '新视频生成',
      audio: '新音频',
    }
    const label = labelMap[type]
    setBusy(true)
    setError('')
    try {
      const receipt = await api.addNode({
        projectId,
        type,
        title: titleMap[type],
        parent: parentId,
        parentCandidate: null,
        position,
        params: {},
      })
      if (currentProjectId.current !== projectId || receipt.projectId !== projectId) return
      const synced = await syncMutation(receipt, label, selectAfterSync ? undefined : receipt.nodeId)
      if (synced && selectAfterSync) await selectCreatedNode(receipt.nodeId)
    } catch (failure) {
      if (currentProjectId.current !== projectId) return
      setError(`创建${label}失败：${errorMessage(failure)}`)
    } finally {
      if (createRequestId.current === requestId) {
        createInFlight.current = false
        setBusy(false)
      }
    }
  }, [api, projectId, selectCreatedNode, syncMutation])

  const createTopic = useCallback(async (position: Node['position'], selectAfterSync = false) => {
    if (mutationBlockedRef.current || createInFlight.current) return
    createInFlight.current = true
    const requestId = ++createRequestId.current
    setBusy(true)
    setError('')
    try {
      const receipt = await api.addNode({
        projectId,
        type: 'topic',
        title: '新选题',
        parent: '',
        parentCandidate: null,
        position,
        params: { candidateCount: 3 },
      })
      if (currentProjectId.current !== projectId || receipt.projectId !== projectId) return
      const synced = await syncMutation(receipt, '选题节点', selectAfterSync ? undefined : receipt.nodeId)
      if (synced && selectAfterSync) await selectCreatedNode(receipt.nodeId)
    } catch (failure) {
      if (currentProjectId.current !== projectId) return
      setError(`创建选题节点失败：${errorMessage(failure)}`)
    } finally {
      if (createRequestId.current === requestId) {
        createInFlight.current = false
        setBusy(false)
      }
    }
  }, [api, projectId, selectCreatedNode, syncMutation])

  const addChild = useCallback((parentId: string, type: ChildNodeType) => {
    if (mutationBlockedRef.current) return
    const parent = graphNodes.find((node) => node.id === parentId)
    if (!parent) return
    const position = allocateNodePosition(graphNodes, {
      x: parent.position.x + parent.size.width + NODE_LAYOUT_GAP,
      y: parent.position.y,
    }, type)
    void createNode(type, parentId, position)
  }, [createNode, graphNodes])

  const saveNodeParams = useCallback(async (nodeId: string, title: string, params: NodeParams, ownerProjectId: string) => {
    if (currentProjectId.current !== ownerProjectId) throw new Error('PROJECT_CHANGED: 工程已切换，未保存旧工程参数。')
    setParamsSaveCount((count) => count + 1)
    const operation = paramsSaveQueue.current.catch(() => undefined).then(async () => {
      if (currentProjectId.current !== ownerProjectId) throw new Error('PROJECT_CHANGED: 工程已切换，未保存旧工程参数。')
      if (pendingSyncRef.current?.receipt.projectId === ownerProjectId) {
        throw new Error('WORKSPACE_SYNC_STALE: 请先重试工程快照同步，再保存参数。')
      }
      const receipt = await api.updateNodeParams(nodeId, title, params, ownerProjectId)
      if (receipt.projectId !== ownerProjectId) throw new Error('PROJECT_CHANGED: 参数保存回执所属工程不一致。')
      if (currentProjectId.current !== ownerProjectId) return false
      return await syncMutation(receipt, '节点参数')
    })
    paramsSaveQueue.current = operation.then(() => undefined, () => undefined)
    try {
      return await operation
    } finally {
      if (currentProjectId.current === ownerProjectId) setParamsSaveCount((count) => Math.max(0, count - 1))
    }
  }, [api, syncMutation])

  const startNodeRun = useCallback(async (nodeId: string, ownerProjectId: string, options?: RunStartOptions): Promise<RunStartResult> => {
    if (currentProjectId.current !== ownerProjectId) {
      return { error: { code: 'PROJECT_CHANGED', message: '工程已切换，未启动运行。' } }
    }
    if (runStartInFlight.current || globalRunBusyRef.current) {
      return { error: { code: 'BUSY', message: '已有运行正在进行，当前无法启动另一个运行。' } }
    }
    if (runStartBlockedRef.current) {
      return { error: { code: 'WORKSPACE_SYNC_STALE', message: '请先完成当前工程操作与快照同步。' } }
    }

    runStartInFlight.current = true
    const requestId = ++runRequestSequence.current
    setRunSubmittingNodeId(nodeId)
    try {
      const current = snapshotRef.current
      const incomingEdges = (current.edges ?? []).filter((edge) => edge.targetNodeId === nodeId && edge.kind === 'connection')
      const selectedEdges = new Set(options?.inputEdgeIds ?? incomingEdges.map((edge) => edge.id))
      const nodeById = new Map((current.nodes ?? []).map((node) => [node.id, node]))
      const selectedPromptIDs = new Set<string>()
      const selectedInputNodeIDs = new Set<string>()
      for (const edge of incomingEdges) {
        if (!selectedEdges.has(edge.id)) continue
        selectedInputNodeIDs.add(edge.sourceNodeId)
        if (nodeById.get(edge.sourceNodeId)?.type === 'prompt') selectedPromptIDs.add(edge.sourceNodeId)
      }
      setRunSubmittingInputNodeIDs([...selectedInputNodeIDs])
      for (const promptNodeID of selectedPromptIDs) {
        const registered = promptFlushers.current.get(promptNodeID)
        if (!registered || registered.projectId !== ownerProjectId) continue
        if (!await registered.flush()) {
          return { error: { code: 'WORKSPACE_SYNC_STALE', message: '提示词已提交，等待工程快照同步后再启动。' } }
        }
      }
      if (currentProjectId.current !== ownerProjectId) {
        return { error: { code: 'PROJECT_CHANGED', message: '工程已切换，未启动运行。' } }
      }
      if (pendingSyncRef.current?.receipt.projectId === ownerProjectId || runStartBlockedRef.current) {
        return { error: { code: 'WORKSPACE_SYNC_STALE', message: '请先完成当前工程操作与快照同步。' } }
      }
      if (onStartRun) return await onStartRun(nodeId, ownerProjectId, options)
      return await startRunAPI(nodeId, ownerProjectId, options)
    } catch (failure) {
      return { error: { code: 'RUN_START_FAILED', message: errorMessage(failure) } }
    } finally {
      if (runRequestSequence.current === requestId) {
        runStartInFlight.current = false
        setRunSubmittingNodeId('')
        setRunSubmittingInputNodeIDs([])
      }
    }
  }, [onStartRun, projectId])

  const model = useMemo(
    () => buildFlowModel(snapshot, addChild, candidateMap, mutationBlocked, {
      paramsEditingDisabled,
      runSubmittingNodeId,
      runSubmittingInputNodeIDs,
      candidateErrors,
      candidateLoading,
      mediaAPI: media,
      mediaGenAPI: mediaGen,
      onUpdateTopicParams: saveNodeParams,
      onUpdateNodeParams: saveNodeParams,
      onStartRun: startNodeRun,
      onGetScriptVersion: api.getScriptVersion,
      onGetNodeAssetVersion: api.getNodeAssetVersion,
      onRegisterPromptFlush: registerPromptFlush,
      onRegisterTopicFlush: registerTopicFlush,
      onRegisterNodeDraftFlush: registerNodeDraftFlush,
      onFlushUpstreamPrompts: flushUpstreamPromptsForNode,
      onSyncGraphReceipt: syncMutation,
      onNodeHandlesMeasured,
      onSetNodeLayout: applyNodeLayout,
      onSetNodeCollapsed: applyNodeCollapsed,
      onLocateNode: locateNode,
      reconnectDropTarget: reconnectDropTarget ?? undefined,
    }),
    [snapshot, addChild, candidateMap, candidateErrors, candidateLoading, mutationBlocked, paramsEditingDisabled, runSubmittingNodeId, runSubmittingInputNodeIDs, media, mediaGen, saveNodeParams, startNodeRun, api.getScriptVersion, api.getNodeAssetVersion, registerPromptFlush, registerTopicFlush, registerNodeDraftFlush, flushUpstreamPromptsForNode, syncMutation, onNodeHandlesMeasured, applyNodeLayout, applyNodeCollapsed, locateNode, reconnectDropTarget],
  )

  useEffect(() => {
    setNodes((current) => reconcileSnapshotNodes(model.nodes, current))
  }, [model, projectId, reconcileSnapshotNodes])

  useEffect(() => {
    setError('')
    paramsSaveQueue.current = Promise.resolve()
    setPendingFocusNodeId('')
    setBusy(false)
    setParamsSaveCount(0)
    runRequestSequence.current += 1
    runStartInFlight.current = false
    setRunSubmittingNodeId('')
    createRequestId.current += 1
    createInFlight.current = false
    initialFit.current = { projectId, shouldFit: Boolean(projectId && snapshotNodeCount.current), done: false }
    if (projectId) void flowRef.current.setViewport({ x: 0, y: 0, zoom: 1 }, { duration: 0 })
    setCreateMenu(null)
  }, [projectId])

  useEffect(() => {
    const fit = initialFit.current
    if (!fit.shouldFit || fit.done || fit.projectId !== projectId || !model.nodes.length) return
    let frame = 0
    let secondFrame = 0
    frame = scheduleFrame(() => {
      secondFrame = scheduleFrame(() => {
        if (currentProjectId.current !== projectId) return
        void flow.fitView({ padding: 0.28, duration: 0 })
        fit.done = true
      })
    })
    return () => {
      cancelScheduledFrame(frame)
      cancelScheduledFrame(secondFrame)
    }
  }, [flow, model.nodes.length, projectId])

  useEffect(() => {
    if (!pendingFocusNodeId || !model.nodes.some((node) => node.id === pendingFocusNodeId)) return
    const nodeId = pendingFocusNodeId
    let frame = 0
    let secondFrame = 0
    frame = scheduleFrame(() => {
      secondFrame = scheduleFrame(() => {
        if (currentProjectId.current !== projectId) return
        void flow.fitView({ nodes: [{ id: nodeId }], padding: 0.35, duration: 180 })
        setPendingFocusNodeId('')
      })
    })
    return () => {
      cancelScheduledFrame(frame)
      cancelScheduledFrame(secondFrame)
    }
  }, [flow, model.nodes, pendingFocusNodeId, projectId])

  const onNodesChange = useCallback((changes: NodeChange<CanvasFlowNode>[]) => {
    setNodes((current) => applyNodeChanges(changes, current))
    handleNodeChanges(changes, nodes)
    for (const change of changes) {
      if (change.type !== 'select' || !change.selected) continue
      setError('')
      void onSelectNode(change.id).catch((failure) => {
        setNodes((current) => current.map((node) => ({
          ...node,
          selected: node.id === snapshot.project?.activeNodeId,
        })))
        setError(`保存节点选择失败：${errorMessage(failure)}`)
      })
    }
  }, [handleNodeChanges, nodes, onSelectNode, snapshot.project?.activeNodeId])

  const selectChain = useCallback((tailNodeId: string) => {
    setError('')
    if (snapshot.project?.activeNodeId === tailNodeId) return
    void onSelectNode(tailNodeId).catch((failure) => {
      setError(`保存链路选择失败：${errorMessage(failure)}`)
    })
  }, [onSelectNode, snapshot.project?.activeNodeId])
  const byId = useMemo(() => nodeMap(graphNodes), [graphNodes])
  const edges = useMemo(() => buildFlowEdges(nodes, snapshot.edges ?? [], measuredHandleLayouts, {
    projectId,
    mutationsDisabled: mutationBlocked,
    scriptVersionSavingEdgeIDs,
    onReconnectTarget: reconnectTarget,
    onReconnectHoverTarget: handleReconnectHoverTarget,
    onOpenRelation: openEdgeRelationFromKeyboard,
  }), [nodes, snapshot.edges, measuredHandleLayouts, projectId, mutationBlocked, scriptVersionSavingEdgeIDs, reconnectTarget, handleReconnectHoverTarget, openEdgeRelationFromKeyboard])
  const relationEdge = relationPopover?.projectId === projectId
    ? (snapshot.edges ?? []).find((edge) => edge.id === relationPopover.edgeId)
    : undefined
  const relationSource = relationEdge ? byId.get(relationEdge.sourceNodeId) : undefined
  const relationTarget = relationEdge ? byId.get(relationEdge.targetNodeId) : undefined
  const relationLocked = Boolean(relationEdge && (
    (snapshot.lockedNodeIds ?? []).includes(relationEdge.sourceNodeId)
    || (snapshot.lockedNodeIds ?? []).includes(relationEdge.targetNodeId)
  ))
  const relationDisabled = mutationBlocked || relationLocked
  const relationVersionSaving = relationEdge ? scriptVersionSavingEdgeIDs.has(relationEdge.id) : false

  const openCreateMenuAt = useCallback((x: number, y: number) => {
    const flowPosition = flowRef.current.screenToFlowPosition({ x, y })
    setCreateMenu({ screenPosition: { x, y }, flowPosition })
  }, [])

  const openCreateMenuAtCenter = useCallback(() => {
    const rect = flowRoot.current?.getBoundingClientRect()
    if (!rect) return
    openCreateMenuAt(rect.left + rect.width / 2, rect.top + rect.height / 2)
  }, [openCreateMenuAt])

  const closeCreateMenu = useCallback((returnFocus: boolean) => {
    setCreateMenu(null)
    if (returnFocus) scheduleFrame(() => flowRoot.current?.focus({ preventScroll: true }))
  }, [])

  const focusCanvas = useCallback(() => {
    flowRoot.current?.focus({ preventScroll: true })
  }, [])

  const handlePaneContextMenu = useCallback((event: ReactMouseEvent | MouseEvent) => {
    event.preventDefault()
    openCreateMenuAt(event.clientX, event.clientY)
  }, [openCreateMenuAt])

  const handleCanvasKeyDown = useCallback((event: KeyboardEvent<HTMLDivElement>) => {
    if (createMenu || !(event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10'))) return
    const target = event.target instanceof Element ? event.target : null
    if (target?.closest('input, textarea, select, button, [contenteditable="true"], .react-flow__node, .react-flow__controls, .react-flow__panel')) return
    event.preventDefault()
    openCreateMenuAtCenter()
  }, [createMenu, openCreateMenuAtCenter])

  const handleCreateMenuSelect = useCallback((type: CanvasCreateType) => {
    const request = createMenu
    closeCreateMenu(true)
    if (!request || mutationBlockedRef.current) return
    if (type === 'topic') void createTopic(request.flowPosition, true)
    else void createNode(type, '', request.flowPosition, true)
  }, [closeCreateMenu, createMenu, createNode, createTopic])

  async function retryCanvasSync() {
    if (!pendingSync || busy) return
    setBusy(true)
    setError('')
    await retryPendingSync(projectId)
    setBusy(false)
  }

  const validConnection = useCallback((connection: Edge | Connection): boolean => {
    if (!connection.source || !connection.target) return false
    const parent = byId.get(connection.source)
    const child = byId.get(connection.target)
    if (!parent || !child || !connection.sourceHandle || !connection.targetHandle) return false
    if (model.nodes.find((node) => node.id === parent.id)?.data.runningLocked) return false
    if (model.nodes.find((node) => node.id === child.id)?.data.runningLocked) return false
    return true
  }, [byId, model.nodes])

  const onConnect = useCallback((connection: Connection) => {
    if (mutationBlocked || !validConnection(connection) || !connection.source || !connection.target) {
      if (!mutationBlocked) setError('连接目标不合法，工程图未修改。')
      return
    }
    void submitConnection(connection.source, connection.target, connection.sourceHandle, connection.targetHandle)
  }, [mutationBlocked, submitConnection, validConnection])

  const onNodeClick: NodeMouseHandler<CanvasFlowNode> = () => {
    setError('')
  }

  return (
    <section
      className="workspace-canvas"
      aria-label="节点画布"
      data-project-id={snapshot.project?.id ?? ''}
      data-project-revision={snapshot.project?.revision ?? 0}
      data-node-count={graphNodes.length}
    >
      <div className="canvas-toolbar" role="toolbar" aria-label="画布操作">
        <div className="canvas-toolbar-title">
          <span className="workspace-kicker">工作台 / 节点图</span>
          <strong>{snapshot.project?.name}</strong>
        </div>
        <span className="canvas-toolbar-spacer" />
        <button type="button" className="canvas-toolbar-btn canvas-reset-btn" onClick={() => void flow.fitView({ padding: 0.28, duration: 180 })}>
          重置视图
        </button>
      </div>

      <div
        className="canvas-flow-root"
        ref={flowRoot}
        tabIndex={0}
        aria-label="画布；按 Shift+F10 或菜单键打开新建菜单"
        onKeyDown={handleCanvasKeyDown}
      >
        {error || workspaceSyncError ? (
          <div className="canvas-message canvas-message-error" role="alert">
            <span>{error || `快照同步失败：${workspaceSyncError?.message || '未知错误'}`}</span>
            {pendingSync ? <button type="button" className="canvas-retry-sync" onClick={() => void retryCanvasSync()} disabled={busy}>仅重试快照同步</button> : null}
            {workspaceSyncError ? <button type="button" className="canvas-retry-sync" onClick={workspaceSyncError.retry}>重试</button> : null}
            {error ? <button type="button" onClick={() => setError('')} aria-label="关闭错误">×</button> : null}
          </div>
        ) : null}
        {!graphNodes.length ? (
          <div className="canvas-empty-overlay" aria-label="空画布提示">
            <span aria-hidden="true">＋</span>
            <strong>从一个选题开始</strong>
            <p>在空白处右键，或按 Shift+F10 新建节点。</p>
          </div>
        ) : null}
        <ReactFlow<CanvasFlowNode>
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          edgeTypes={edgeTypes}
          onNodesChange={onNodesChange}
          onConnect={onConnect}
          onPaneClick={focusCanvas}
          onPaneContextMenu={handlePaneContextMenu}
          isValidConnection={validConnection}
          onNodeClick={onNodeClick}
          onEdgeClick={openConnectionRelation}
          onNodeDoubleClick={(_event, node) => void flow.fitView({ nodes: [{ id: node.id }], padding: 0.35, duration: 180 })}
          onError={(code, message) => setError(`画布渲染错误 ${code}：${message}`)}
          minZoom={0.6}
          maxZoom={1.6}
          nodesDraggable={!mutationBlocked}
          nodesConnectable={!mutationBlocked}
          nodesFocusable
          edgesFocusable={false}
          elementsSelectable
          deleteKeyCode={null}
          panOnDrag
          zoomOnDoubleClick={false}
          defaultEdgeOptions={{ type: 'workspace', focusable: false, selectable: false }}
          connectionLineComponent={CanvasConnectionLine}
          proOptions={{ hideAttribution: false }}
          aria-label="工作台节点画布；使用鼠标平移与缩放，双击节点聚焦。"
        >
          <Background variant={BackgroundVariant.Dots} gap={22} size={2} patternClassName="canvas-dot-pattern" style={{ zIndex: 0 }} />
          <Controls showInteractive={false} position="bottom-right" />
          <Panel position="bottom-left" className="canvas-legend">
            <span><i className="legend-mark path-mark" />选中路径</span>
            <span><i className="legend-mark lock-mark" />运行锁</span>
            <span>滚轮缩放 · 拖动画布平移 · 双击节点聚焦</span>
          </Panel>
          <Panel position="bottom-center" className="canvas-quickbar-panel">
            <ChainQuickBar
              chains={snapshot.chains ?? []}
              nodes={graphNodes}
              activeNodeId={snapshot.project?.activeNodeId ?? ''}
              onSelectNode={selectChain}
            />
          </Panel>
        </ReactFlow>
        <CanvasEdgeRelationPopover
          projectId={projectId}
          relationPopover={relationPopover}
          relationEdge={relationEdge}
          relationSource={relationSource}
          relationTarget={relationTarget}
          relationLocked={relationLocked}
          relationDisabled={relationDisabled}
          relationVersionSaving={relationVersionSaving}
          relationPopoverRef={relationPopoverRef}
          relationCloseRef={relationCloseRef}
          onCloseRelation={closeEdgeRelation}
          onUpdateEdgeScriptVersion={updateEdgeScriptVersion}
          onRequestConnectionEdit={requestConnectionEdit}
        />
      </div>
      {createMenu ? (
        <CanvasContextMenu
          screenPosition={createMenu.screenPosition}
          disabled={mutationBlocked}
          onCreate={handleCreateMenuSelect}
          onClose={closeCreateMenu}
        />
      ) : null}

      <CanvasDisconnectConfirmation
        projectId={projectId}
        confirmIntent={confirmIntent}
        confirmEdge={confirmIntent ? (snapshot.edges ?? []).find((edge) => edge.id === confirmIntent.edgeId) : undefined}
        sourceTitle={confirmIntent ? byId.get(confirmIntent.sourceId)?.title ?? confirmIntent.sourceId : ''}
        targetTitle={confirmIntent ? byId.get(confirmIntent.targetId)?.title ?? confirmIntent.targetId : ''}
        connectSubmitting={connectSubmitting}
        pendingSync={Boolean(pendingSync)}
        confirmCancelRef={confirmCancelRef}
        onDismiss={dismissConfirmation}
        onSubmit={submitConnectionEdit}
      />
    </section>
  )
}

export function WorkspaceCanvas({ snapshot, onSelectNode, onGraphMutation, onRegisterDraftFlush, onRegisterNodeLocator, api = graphAPI, media = defaultMediaAPI, mediaGen = defaultMediaGenAPI, candidateFixtures, onStartRun = startRunAPI, workspaceSyncError }: Props) {
  return (
    <ReactFlowProvider>
      <CanvasBody snapshot={snapshot} onSelectNode={onSelectNode} onGraphMutation={onGraphMutation} onRegisterDraftFlush={onRegisterDraftFlush} onRegisterNodeLocator={onRegisterNodeLocator} api={api} media={media} mediaGen={mediaGen} candidateFixtures={candidateFixtures} onStartRun={onStartRun} workspaceSyncError={workspaceSyncError} />
    </ReactFlowProvider>
  )
}
