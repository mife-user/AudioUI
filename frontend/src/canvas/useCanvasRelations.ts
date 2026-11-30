import { useCallback, useEffect, useRef, useState, type MutableRefObject, type RefObject, type Dispatch, type SetStateAction, type MouseEvent as ReactMouseEvent } from 'react'
import type { Edge } from '@xyflow/react'
import type { Edge as ProjectEdge, GraphMutationReceipt, WorkspaceSnapshot } from '../../bindings/audio-ui/internal/domain/entity'
import { EdgeRole } from '../../bindings/audio-ui/internal/domain/valueobject'
import type { GraphAPI } from './graphApi'
import { inputHandleId, isMultimodalNodeType, parseTargetHandleRole } from './flowModel'

type Params = {
  projectId: string
  currentProjectId: MutableRefObject<string>
  snapshotRef: MutableRefObject<WorkspaceSnapshot>
  flowRoot: RefObject<HTMLDivElement | null>
  api: GraphAPI
  mutationBlockedRef: MutableRefObject<boolean>
  runStartInFlight: MutableRefObject<boolean>
  syncMutation: (receipt: GraphMutationReceipt, label: string, focusNodeId?: string) => Promise<boolean>
  setError: Dispatch<SetStateAction<string>>
}

export type DisconnectIntent = {
  projectId: string
  edgeId: string
  sourceId: string
  targetId: string
}

export type RelationPopoverState = {
  projectId: string
  edgeId: string
  x: number
  y: number
  returnFocus: Element
}

function scheduleFrame(callback: FrameRequestCallback): void {
  if (typeof window.requestAnimationFrame === 'function') window.requestAnimationFrame(callback)
  else window.setTimeout(() => callback(Date.now()), 0)
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

function sameEdgeIdentity(left: ProjectEdge, right: ProjectEdge): boolean {
  return left.id === right.id
    && left.sourceNodeId === right.sourceNodeId
    && (left.sourcePort || 'default') === (right.sourcePort || 'default')
    && left.targetNodeId === right.targetNodeId
    && left.kind === right.kind
    && (left.edgeRole || EdgeRole.EdgeRoleDefault) === (right.edgeRole || EdgeRole.EdgeRoleDefault)
    && (left.sourceVersion ?? 0) === (right.sourceVersion ?? 0)
}

export function useCanvasRelations({
  projectId,
  currentProjectId,
  snapshotRef,
  flowRoot,
  api,
  mutationBlockedRef,
  runStartInFlight,
  syncMutation,
  setError,
}: Params) {
  const [connectSubmitting, setConnectSubmitting] = useState(false)
  const [scriptVersionSavingEdgeIDs, setScriptVersionSavingEdgeIDs] = useState<Set<string>>(() => new Set())
  const [confirmIntent, setConfirmIntent] = useState<DisconnectIntent | null>(null)
  const [relationPopover, setRelationPopover] = useState<RelationPopoverState | null>(null)
  const [reconnectDropTarget, setReconnectDropTarget] = useState<{ nodeId: string; valid: boolean } | null>(null)
  const relationPopoverRef = useRef<HTMLDivElement>(null)
  const relationCloseRef = useRef<HTMLButtonElement>(null)
  const confirmCancelRef = useRef<HTMLButtonElement>(null)
  const confirmReturnFocus = useRef<HTMLElement | null>(null)
  const connectInFlight = useRef(false)
  const scriptVersionInFlight = useRef(new Set<string>())

  const openEdgeRelationAt = useCallback((edgeId: string, clientX: number, clientY: number, returnFocus: Element) => {
    const bounds = flowRoot.current?.getBoundingClientRect()
    if (!bounds) return
    const width = 296
    const height = 190
    setRelationPopover({
      projectId,
      edgeId,
      x: Math.max(8, Math.min(bounds.width - width - 8, clientX - bounds.left + 8)),
      y: Math.max(8, Math.min(bounds.height - height - 8, clientY - bounds.top + 8)),
      returnFocus,
    })
  }, [flowRoot, projectId])

  const openEdgeRelationFromKeyboard = useCallback((edgeId: string, anchor: Element) => {
    const bounds = anchor.getBoundingClientRect()
    openEdgeRelationAt(edgeId, bounds.left + bounds.width / 2, bounds.top + bounds.height / 2, anchor)
  }, [openEdgeRelationAt])

  const closeEdgeRelation = useCallback((returnFocus = false) => {
    const anchor = relationPopover?.returnFocus as (Element & { focus?: () => void }) | undefined
    setRelationPopover(null)
    if (returnFocus && anchor?.focus) scheduleFrame(() => anchor.focus?.())
  }, [relationPopover])

  useEffect(() => {
    if (!relationPopover) return
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Element) || !relationPopoverRef.current?.contains(event.target)) closeEdgeRelation()
    }
    document.addEventListener('pointerdown', onPointerDown)
    return () => document.removeEventListener('pointerdown', onPointerDown)
  }, [closeEdgeRelation, relationPopover])

  const snapshotEdges = snapshotRef.current.edges
  useEffect(() => {
    if (!relationPopover) return
    if (relationPopover.projectId !== projectId || !(snapshotEdges ?? []).some((edge) => edge.id === relationPopover.edgeId)) {
      closeEdgeRelation()
    }
  }, [closeEdgeRelation, projectId, relationPopover, snapshotEdges])

  useEffect(() => {
    if (relationPopover) relationCloseRef.current?.focus()
  }, [relationPopover])

  useEffect(() => {
    setConfirmIntent(null)
    confirmReturnFocus.current = null
    setRelationPopover(null)
    setReconnectDropTarget(null)
    connectInFlight.current = false
    setConnectSubmitting(false)
  }, [projectId])

  useEffect(() => {
    if (confirmIntent) confirmCancelRef.current?.focus()
  }, [confirmIntent])

  const openConnectionRelation = useCallback((event: ReactMouseEvent, edge: Edge) => {
    setError('')
    openEdgeRelationAt(edge.id, event.clientX, event.clientY, event.currentTarget)
  }, [openEdgeRelationAt, setError])

  const updateEdgeScriptVersion = useCallback(async (edge: ProjectEdge, version: number) => {
    if (currentProjectId.current !== projectId || mutationBlockedRef.current || runStartInFlight.current || scriptVersionInFlight.current.has(edge.id)) return
    const current = snapshotRef.current
    const liveEdge = (current.edges ?? []).find((candidate) => candidate.id === edge.id)
    if (!liveEdge || liveEdge.sourceNodeId !== edge.sourceNodeId || liveEdge.targetNodeId !== edge.targetNodeId || liveEdge.kind !== 'connection') return
    if ((liveEdge.sourceVersion ?? 0) === version) return
    const source = (current.nodes ?? []).find((candidate) => candidate.id === liveEdge.sourceNodeId)
    const isScriptSource = source?.type === 'script'
    const isMultimodalSource = source ? isMultimodalNodeType(source.type) : false
    if (!source || (!isScriptSource && !isMultimodalSource)) return
    const locked = new Set(current.lockedNodeIds ?? [])
    if (locked.has(liveEdge.sourceNodeId) || locked.has(liveEdge.targetNodeId)) return

    scriptVersionInFlight.current.add(edge.id)
    setScriptVersionSavingEdgeIDs((currentIDs) => new Set(currentIDs).add(edge.id))
    const label = isScriptSource ? 'Script 输入版本' : '多模态输入版本'
    try {
      const receipt = isScriptSource
        ? await api.setEdgeScriptVersion(edge.id, version, projectId)
        : await (api.setEdgeSourceVersion ?? api.setEdgeScriptVersion)(edge.id, version, projectId)
      if (currentProjectId.current !== projectId || receipt.projectId !== projectId) return
      await syncMutation(receipt, label)
    } catch (failure) {
      if (currentProjectId.current === projectId) setError(`保存${label}失败：${errorMessage(failure)}`)
    } finally {
      scriptVersionInFlight.current.delete(edge.id)
      setScriptVersionSavingEdgeIDs((currentIDs) => {
        const next = new Set(currentIDs)
        next.delete(edge.id)
        return next
      })
    }
  }, [api, currentProjectId, mutationBlockedRef, projectId, runStartInFlight, setError, snapshotRef, syncMutation])

  const handleReconnectHoverTarget = useCallback((nodeId: string | null, valid: boolean) => {
    setReconnectDropTarget((current) => {
      if (!nodeId) return current === null ? current : null
      if (current?.nodeId === nodeId && current.valid === valid) return current
      return { nodeId, valid }
    })
  }, [])

  const reconnectTarget = useCallback(async (
    expectedProjectId: string,
    expectedEdge: ProjectEdge,
    targetNodeId: string,
    targetHandleId?: string | null,
  ) => {
    const ownerProjectId = expectedProjectId
    if (ownerProjectId !== projectId || currentProjectId.current !== ownerProjectId || mutationBlockedRef.current || runStartInFlight.current
      || connectInFlight.current || scriptVersionInFlight.current.has(expectedEdge.id)) return
    const current = snapshotRef.current
    const liveEdge = (current.edges ?? []).find((edge) => edge.id === expectedEdge.id)
    if (!liveEdge || !sameEdgeIdentity(liveEdge, expectedEdge)) {
      setError('连接已发生变化，原连接保持不变。请按当前画布重试。')
      return
    }
    if (liveEdge.kind !== 'connection') return
    const target = (current.nodes ?? []).find((node) => node.id === targetNodeId)
    const currentRole = liveEdge.edgeRole || EdgeRole.EdgeRoleDefault
    const nextRole = target ? parseTargetHandleRole(target.type, targetHandleId) : EdgeRole.EdgeRoleDefault
    if (targetNodeId === liveEdge.targetNodeId && nextRole === currentRole) return
    const locked = new Set(current.lockedNodeIds ?? [])
    if (!target || !inputHandleId(target) || locked.has(liveEdge.sourceNodeId) || locked.has(liveEdge.targetNodeId) || locked.has(targetNodeId)) {
      setError('连接目标不存在或处于运行锁中，原连接保持不变。')
      return
    }

    connectInFlight.current = true
    setConnectSubmitting(true)
    setError('')
    try {
      const request: Parameters<GraphAPI['reconnectTarget']>[0] = {
        projectId: ownerProjectId,
        expectedEdge: {
          ...liveEdge,
          sourcePort: liveEdge.sourcePort || 'default',
          edgeRole: currentRole,
        },
        targetNodeId,
      }
      if (nextRole !== EdgeRole.EdgeRoleDefault || currentRole !== EdgeRole.EdgeRoleDefault) {
        request.edgeRole = nextRole
      }
      const receipt = await api.reconnectTarget(request)
      if (currentProjectId.current !== ownerProjectId || receipt.projectId !== ownerProjectId) return
      await syncMutation(receipt, '改接连接')
    } catch (failure) {
      if (currentProjectId.current === ownerProjectId) setError(errorMessage(failure))
    } finally {
      connectInFlight.current = false
      setConnectSubmitting(false)
    }
  }, [api, currentProjectId, mutationBlockedRef, projectId, runStartInFlight, setError, snapshotRef, syncMutation])

  const submitConnection = useCallback(async (
    sourceId: string,
    targetId: string,
    _sourceHandle?: string | null,
    targetHandle?: string | null,
  ) => {
    if (connectInFlight.current || mutationBlockedRef.current) return
    connectInFlight.current = true
    setConnectSubmitting(true)
    const ownerProjectId = projectId
    setError('')
    try {
      const target = (snapshotRef.current.nodes ?? []).find((node) => node.id === targetId)
      const edgeRole = target ? parseTargetHandleRole(target.type, targetHandle) : EdgeRole.EdgeRoleDefault
      const receipt = edgeRole !== EdgeRole.EdgeRoleDefault && api.connectSlot
        ? await api.connectSlot({
            projectId: ownerProjectId,
            sourceNodeId: sourceId,
            sourcePort: 'default',
            targetNodeId: targetId,
            edgeRole,
          })
        : await api.connect(sourceId, targetId, ownerProjectId)
      if (currentProjectId.current !== ownerProjectId || receipt.projectId !== ownerProjectId) return
      await syncMutation(receipt, '连接')
    } catch (failure) {
      if (currentProjectId.current === ownerProjectId) setError(errorMessage(failure))
    } finally {
      connectInFlight.current = false
      setConnectSubmitting(false)
    }
  }, [api, currentProjectId, mutationBlockedRef, projectId, setError, snapshotRef, syncMutation])

  const requestConnectionEdit = useCallback((intent: DisconnectIntent) => {
    if (mutationBlockedRef.current) return
    confirmReturnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
    setConfirmIntent(intent)
  }, [mutationBlockedRef])

  const dismissConfirmation = useCallback((force = false) => {
    if (connectSubmitting && !force) return
    setConfirmIntent(null)
    confirmReturnFocus.current?.focus()
    confirmReturnFocus.current = null
  }, [connectSubmitting])

  const submitConnectionEdit = useCallback(async () => {
    if (!confirmIntent || connectInFlight.current || mutationBlockedRef.current) return
    const intent = confirmIntent
    connectInFlight.current = true
    setConnectSubmitting(true)
    setError('')
    try {
      const receipt = await api.disconnect(intent.edgeId, intent.projectId)
      if (currentProjectId.current !== intent.projectId || receipt.projectId !== intent.projectId) return
      dismissConfirmation(true)
      await syncMutation(receipt, '断开连接')
    } catch (failure) {
      if (currentProjectId.current !== intent.projectId) return
      dismissConfirmation(true)
      setError(errorMessage(failure))
    } finally {
      connectInFlight.current = false
      setConnectSubmitting(false)
    }
  }, [api, confirmIntent, currentProjectId, dismissConfirmation, mutationBlockedRef, setError, syncMutation])

  return {
    connectSubmitting,
    scriptVersionSavingEdgeIDs,
    confirmIntent,
    relationPopover,
    reconnectDropTarget,
    relationPopoverRef,
    relationCloseRef,
    confirmCancelRef,
    connectInFlight,
    openEdgeRelationAt,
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
  }
}
