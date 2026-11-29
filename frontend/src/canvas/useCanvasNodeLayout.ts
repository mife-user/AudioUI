import { useCallback, useEffect, useRef, type Dispatch, type MutableRefObject, type SetStateAction } from 'react'
import { type NodeChange } from '@xyflow/react'
import type { GraphMutationReceipt, Node } from '../../bindings/audio-ui/internal/domain/entity'
import type { GraphAPI } from './graphApi'
import { COLLAPSED_NODE_HEIGHT, type CanvasFlowNode } from './flowModel'
import { preserveCanvasNodeViewState } from './nodeState'

type PendingPosition = {
  x: number
  y: number
}

type PendingLayout = {
  x: number
  y: number
  width: number
  height: number
}

type Params = {
  projectId: string
  graphNodes: Node[]
  api: GraphAPI
  setNodes: Dispatch<SetStateAction<CanvasFlowNode[]>>
  currentProjectId: MutableRefObject<string>
  mutationBlockedRef: MutableRefObject<boolean>
  syncMutation: (receipt: GraphMutationReceipt, label: string, focusNodeId?: string) => Promise<boolean>
  setError: Dispatch<SetStateAction<string>>
  getFlowNode: (nodeId: string) => CanvasFlowNode | undefined
}

const MOVE_DEBOUNCE_MS = 240

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

export function useCanvasNodeLayout({
  projectId,
  graphNodes,
  api,
  setNodes,
  currentProjectId,
  mutationBlockedRef,
  syncMutation,
  setError,
  getFlowNode,
}: Params) {
  const moveTimers = useRef(new Map<string, number>())
  const moveQueues = useRef(new Map<string, Promise<void>>())
  const layoutSaveQueues = useRef(new Map<string, Promise<void>>())
  const resizingNodeIds = useRef(new Set<string>())
  const lastPersistedPositions = useRef(new Map<string, PendingPosition>())
  const lastPersistedSizes = useRef(new Map<string, { width: number; height: number }>())
  const pendingPositions = useRef(new Map<string, PendingPosition>())
  const pendingLayouts = useRef(new Map<string, PendingLayout>())
  const pendingCollapsed = useRef(new Map<string, boolean>())
  const collapsingNodes = useRef(new Set<string>())

  const schedulePositionSave = useCallback((nodeId: string, position: PendingPosition) => {
    if (!projectId || currentProjectId.current !== projectId) return
    const ownerProjectId = projectId
    const key = `${ownerProjectId}:${nodeId}`
    const previous = moveTimers.current.get(key)
    if (previous) window.clearTimeout(previous)
    const timer = window.setTimeout(() => {
      moveTimers.current.delete(key)
      const earlier = moveQueues.current.get(key) ?? Promise.resolve()
      const next = earlier.catch(() => undefined).then(async () => {
        const latest = pendingPositions.current.get(key)
        if (currentProjectId.current !== ownerProjectId || !latest || latest.x !== position.x || latest.y !== position.y) return
        const lastSaved = lastPersistedPositions.current.get(key) ?? { ...position }
        try {
          const receipt = await api.moveNode(nodeId, position.x, position.y, ownerProjectId)
          if (currentProjectId.current !== ownerProjectId) return
          const synced = await syncMutation(receipt, '节点位置')
          if (synced) lastPersistedPositions.current.set(key, { ...position })
        } catch (failure) {
          if (currentProjectId.current !== ownerProjectId) return
          pendingPositions.current.delete(key)
          lastPersistedPositions.current.set(key, { ...lastSaved })
          setNodes((current) => current.map((node) => node.id === nodeId ? { ...node, position: lastSaved } : node))
          setError(`保存节点位置失败：${errorMessage(failure)}`)
        }
      })
      moveQueues.current.set(key, next)
      void next.then(() => {
        if (moveQueues.current.get(key) === next) moveQueues.current.delete(key)
      })
    }, MOVE_DEBOUNCE_MS)
    moveTimers.current.set(key, timer)
  }, [api, currentProjectId, projectId, setError, setNodes, syncMutation])

  const saveNodeLayout = useCallback(async (nodeId: string, x: number, y: number, width: number, height: number) => {
    if (!projectId || currentProjectId.current !== projectId) return
    const ownerProjectId = projectId
    const key = `${ownerProjectId}:${nodeId}`
    const node = graphNodes.find((candidate) => candidate.id === nodeId)
    if (!node) return
    const previous = layoutSaveQueues.current.get(key) ?? Promise.resolve()
    const next = previous.catch(() => undefined).then(async () => {
      const latest = pendingLayouts.current.get(key)
      if (currentProjectId.current !== ownerProjectId || !latest
        || latest.x !== x || latest.y !== y || latest.width !== width || latest.height !== height) return
      try {
        const receipt = await api.setNodeLayout(nodeId, x, y, width, height, ownerProjectId)
        if (currentProjectId.current !== ownerProjectId) return
        if (receipt.projectId !== ownerProjectId) throw new Error('工程布局回执所属工程不一致。')
        const synced = await syncMutation(receipt, '节点布局')
        const pendingLayout = pendingLayouts.current.get(key)
        if (synced && pendingLayout?.x === x && pendingLayout.y === y && pendingLayout.width === width && pendingLayout.height === height) {
          pendingLayouts.current.delete(key)
          pendingPositions.current.delete(key)
          lastPersistedPositions.current.set(key, { x, y })
          lastPersistedSizes.current.set(key, { width, height })
        }
      } catch (failure) {
        if (currentProjectId.current !== ownerProjectId) return
        const pendingLayout = pendingLayouts.current.get(key)
        if (pendingLayout?.x !== x || pendingLayout.y !== y || pendingLayout.width !== width || pendingLayout.height !== height) return
        pendingLayouts.current.delete(key)
        pendingPositions.current.delete(key)
        const lastPosition = lastPersistedPositions.current.get(key) ?? node.position
        const lastSize = lastPersistedSizes.current.get(key) ?? node.size
        setNodes((current) => current.map((flowNode) => flowNode.id === nodeId
          ? {
              ...flowNode,
              position: { ...lastPosition },
              style: { ...flowNode.style, width: lastSize.width, height: lastSize.height },
            }
          : flowNode))
        setError(`保存节点布局失败：${errorMessage(failure)}`)
      }
    })
    layoutSaveQueues.current.set(key, next)
    void next.then(() => {
      if (layoutSaveQueues.current.get(key) === next) layoutSaveQueues.current.delete(key)
    })
    await next
  }, [api, currentProjectId, graphNodes, projectId, setError, setNodes, syncMutation])

  const applyNodeLayout = useCallback((nodeId: string, width: number, height: number) => {
    if (!projectId || currentProjectId.current !== projectId || mutationBlockedRef.current) return
    const node = getFlowNode(nodeId)
    if (!node || (node.style?.width === width && node.style?.height === height)) return
    const position = { x: node.position.x, y: node.position.y }
    const layout = { ...position, width, height }
    const key = `${projectId}:${nodeId}`
    const timer = moveTimers.current.get(key)
    if (timer) {
      window.clearTimeout(timer)
      moveTimers.current.delete(key)
    }
    pendingPositions.current.delete(key)
    pendingLayouts.current.set(key, layout)
    setNodes((current) => current.map((flowNode) => flowNode.id === nodeId
      ? { ...flowNode, position, style: { ...flowNode.style, width, height } }
      : flowNode))
    void saveNodeLayout(nodeId, layout.x, layout.y, layout.width, layout.height)
  }, [currentProjectId, getFlowNode, mutationBlockedRef, projectId, saveNodeLayout, setNodes])

  const applyNodeCollapsed = useCallback(async (nodeId: string, collapsed: boolean) => {
    if (!projectId || currentProjectId.current !== projectId || mutationBlockedRef.current) return
    const ownerProjectId = projectId
    const key = `${ownerProjectId}:${nodeId}`
    if (collapsingNodes.current.has(key)) return
    const node = getFlowNode(nodeId)
    if (!node || Boolean(node.data.node.collapsed) === collapsed) return
    collapsingNodes.current.add(key)
    pendingCollapsed.current.set(key, collapsed)
    setNodes((current) => current.map((flowNode) => flowNode.id === nodeId
      ? {
          ...flowNode,
          data: { ...flowNode.data, node: { ...flowNode.data.node, collapsed } },
          style: { ...flowNode.style, height: collapsed ? COLLAPSED_NODE_HEIGHT : flowNode.data.node.size.height },
        }
      : flowNode))
    try {
      const receipt = await api.setNodeCollapsed(nodeId, collapsed, ownerProjectId)
      if (currentProjectId.current !== ownerProjectId) return
      if (receipt.projectId !== ownerProjectId) throw new Error('节点折叠回执所属工程不一致。')
      await syncMutation(receipt, '节点折叠状态')
    } catch (failure) {
      if (currentProjectId.current !== ownerProjectId || pendingCollapsed.current.get(key) !== collapsed) return
      pendingCollapsed.current.delete(key)
      const storedNode = graphNodes.find((candidate) => candidate.id === nodeId)
      const restoredCollapsed = Boolean(storedNode?.collapsed)
      const pendingLayout = pendingLayouts.current.get(key)
      const expandedHeight = pendingLayout?.height ?? storedNode?.size.height ?? node.data.node.size.height
      setNodes((current) => current.map((flowNode) => flowNode.id === nodeId
        ? {
            ...flowNode,
            data: { ...flowNode.data, node: { ...flowNode.data.node, collapsed: restoredCollapsed } },
            style: { ...flowNode.style, height: restoredCollapsed ? COLLAPSED_NODE_HEIGHT : expandedHeight },
          }
        : flowNode))
      setError(`保存节点折叠状态失败：${errorMessage(failure)}`)
    } finally {
      collapsingNodes.current.delete(key)
    }
  }, [api, currentProjectId, getFlowNode, graphNodes, mutationBlockedRef, projectId, setError, setNodes, syncMutation])

  const handleNodeChanges = useCallback((changes: NodeChange<CanvasFlowNode>[], nodes: CanvasFlowNode[]) => {
    const positionChanges = new Map(changes.flatMap((change) => change.type === 'position' && change.position
      ? [[change.id, { x: change.position.x, y: change.position.y }] as const]
      : []))
    const resizeStarted = new Set(changes.flatMap((change) => change.type === 'dimensions' && change.resizing === true
      ? [change.id]
      : []))
    const layoutChanges = new Set(changes.flatMap((change) => change.type === 'dimensions' && change.resizing === false && change.dimensions
      ? [change.id]
      : []))
    for (const nodeId of resizeStarted) {
      resizingNodeIds.current.add(nodeId)
      const key = `${projectId}:${nodeId}`
      const timer = moveTimers.current.get(key)
      if (timer) {
        window.clearTimeout(timer)
        moveTimers.current.delete(key)
      }
      pendingPositions.current.delete(key)
    }
    for (const nodeId of layoutChanges) resizingNodeIds.current.delete(nodeId)
    for (const change of changes) {
      if (change.type === 'position' && change.position) {
        const key = `${projectId}:${change.id}`
        if (resizingNodeIds.current.has(change.id) || layoutChanges.has(change.id) || pendingLayouts.current.has(key)) continue
        const position = { x: change.position.x, y: change.position.y }
        pendingPositions.current.set(key, position)
        if (change.dragging !== true) schedulePositionSave(change.id, position)
      }
      if (change.type === 'dimensions' && change.resizing === false && change.dimensions) {
        const flowNode = nodes.find((node) => node.id === change.id)
        if (!flowNode) continue
        const key = `${projectId}:${change.id}`
        const position = positionChanges.get(change.id) ?? pendingPositions.current.get(key) ?? flowNode.position
        const layout = { x: position.x, y: position.y, width: change.dimensions.width, height: change.dimensions.height }
        pendingLayouts.current.set(key, layout)
        const timer = moveTimers.current.get(key)
        if (timer) {
          window.clearTimeout(timer)
          moveTimers.current.delete(key)
        }
        pendingPositions.current.delete(key)
        setNodes((current) => current.map((node) => node.id === change.id
          ? {
              ...node,
              position,
              style: { ...node.style, width: change.dimensions?.width, height: change.dimensions?.height },
            }
          : node))
        void saveNodeLayout(change.id, position.x, position.y, change.dimensions.width, change.dimensions.height)
      }
    }
  }, [projectId, saveNodeLayout, schedulePositionSave, setNodes])

  const reconcileSnapshotNodes = useCallback((nextNodes: CanvasFlowNode[], currentNodes: CanvasFlowNode[]) => {
    return preserveCanvasNodeViewState(nextNodes, currentNodes, projectId).map((node) => {
      const key = `${projectId}:${node.id}`
      let nextNode = node
      const collapsedOverride = pendingCollapsed.current.get(key)
      if (collapsedOverride !== undefined) {
        if (Boolean(node.data.node.collapsed) === collapsedOverride) {
          pendingCollapsed.current.delete(key)
        } else {
          nextNode = {
            ...node,
            data: { ...node.data, node: { ...node.data.node, collapsed: collapsedOverride } },
            style: {
              ...node.style,
              height: collapsedOverride ? COLLAPSED_NODE_HEIGHT : node.data.node.size.height,
            },
          }
        }
      }
      const pending = pendingPositions.current.get(key)
      if (pending && pending.x === nextNode.position.x && pending.y === nextNode.position.y) {
        pendingPositions.current.delete(key)
        lastPersistedPositions.current.set(key, { ...nextNode.position })
        lastPersistedSizes.current.set(key, { ...nextNode.data.node.size })
        return nextNode
      }
      const pendingLayout = pendingLayouts.current.get(key)
      if (pendingLayout?.x === nextNode.position.x && pendingLayout.y === nextNode.position.y
        && pendingLayout.width === nextNode.data.node.size.width && pendingLayout.height === nextNode.data.node.size.height) {
        pendingLayouts.current.delete(key)
        lastPersistedPositions.current.set(key, { ...nextNode.position })
        lastPersistedSizes.current.set(key, { ...nextNode.data.node.size })
        return nextNode
      }
      if (pendingLayout) {
        return {
          ...nextNode,
          position: { x: pendingLayout.x, y: pendingLayout.y },
          style: {
            ...nextNode.style,
            width: pendingLayout.width,
            height: nextNode.data.node.collapsed ? COLLAPSED_NODE_HEIGHT : pendingLayout.height,
          },
        }
      }
      if (pending) return { ...nextNode, position: pending }
      lastPersistedPositions.current.set(key, { ...nextNode.position })
      lastPersistedSizes.current.set(key, { ...nextNode.data.node.size })
      return nextNode
    })
  }, [projectId])

  useEffect(() => {
    resizingNodeIds.current.clear()
    for (const [key, timer] of moveTimers.current) {
      if (key.startsWith(`${projectId}:`)) continue
      window.clearTimeout(timer)
      moveTimers.current.delete(key)
      pendingPositions.current.delete(key)
      lastPersistedPositions.current.delete(key)
      lastPersistedSizes.current.delete(key)
      moveQueues.current.delete(key)
    }
    for (const key of pendingLayouts.current.keys()) {
      if (!key.startsWith(`${projectId}:`)) pendingLayouts.current.delete(key)
    }
    for (const key of pendingCollapsed.current.keys()) {
      if (!key.startsWith(`${projectId}:`)) pendingCollapsed.current.delete(key)
    }
    collapsingNodes.current.clear()
  }, [projectId])

  useEffect(() => () => {
    for (const timer of moveTimers.current.values()) window.clearTimeout(timer)
    moveTimers.current.clear()
  }, [])

  return { applyNodeLayout, applyNodeCollapsed, handleNodeChanges, reconcileSnapshotNodes }
}
