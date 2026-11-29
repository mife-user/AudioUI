import { useCallback, useEffect, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from 'react'
import type { GraphMutationReceipt } from '../../bindings/audio-ui/internal/domain/entity'

type PendingSync = {
  receipt: GraphMutationReceipt
  label: string
  focusNodeId?: string
}

type Params = {
  projectId: string
  projectRevision: number
  currentProjectId: MutableRefObject<string>
  onGraphMutation?: (receipt: GraphMutationReceipt) => void | Promise<void>
  setError: Dispatch<SetStateAction<string>>
  setPendingFocusNodeId: Dispatch<SetStateAction<string>>
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

export function useCanvasMutationSync({ projectId, projectRevision, currentProjectId, onGraphMutation, setError, setPendingFocusNodeId }: Params) {
  const [pendingSync, setPendingSync] = useState<PendingSync | null>(null)
  const pendingSyncRef = useRef<PendingSync | null>(null)
  const lastSyncedRevision = useRef({ projectId, revision: projectRevision })

  if (lastSyncedRevision.current.projectId !== projectId) {
    lastSyncedRevision.current = { projectId, revision: projectRevision }
  } else if (projectRevision > lastSyncedRevision.current.revision) {
    lastSyncedRevision.current = { projectId, revision: projectRevision }
  }

  const syncMutation = useCallback(async (receipt: GraphMutationReceipt, label: string, focusNodeId?: string) => {
    try {
      await onGraphMutation?.(receipt)
      if (currentProjectId.current !== receipt.projectId) return false
      const current = lastSyncedRevision.current
      const revision = current.projectId === receipt.projectId ? Math.max(current.revision, receipt.projectRevision) : receipt.projectRevision
      lastSyncedRevision.current = { projectId: receipt.projectId, revision }
      const pending = pendingSyncRef.current
      if (pending?.receipt.projectId === receipt.projectId && pending.receipt.projectRevision > revision) return true
      pendingSyncRef.current = null
      setPendingSync(null)
      setError('')
      if (focusNodeId) setPendingFocusNodeId(focusNodeId)
      return true
    } catch (failure) {
      if (currentProjectId.current !== receipt.projectId) return false
      const current = lastSyncedRevision.current
      if (current.projectId === receipt.projectId && current.revision >= receipt.projectRevision) {
        const pending = pendingSyncRef.current
        if (pending?.receipt.projectId === receipt.projectId && pending.receipt.projectRevision <= current.revision) {
          pendingSyncRef.current = null
          setPendingSync(null)
          setError('')
        }
        return true
      }
      const existing = pendingSyncRef.current
      if (existing?.receipt.projectId === receipt.projectId && existing.receipt.projectRevision > receipt.projectRevision) return false
      const pending = { receipt, label, focusNodeId }
      pendingSyncRef.current = pending
      setPendingSync(pending)
      setError(`${label}已保存，但画布同步失败：${errorMessage(failure)}。请重试同步，不要重复创建。`)
      return false
    }
  }, [currentProjectId, onGraphMutation, setError, setPendingFocusNodeId])

  const retryPendingSync = useCallback(async (ownerProjectId: string) => {
    const pending = pendingSyncRef.current
    if (!pending || pending.receipt.projectId !== ownerProjectId) return true
    return await syncMutation(pending.receipt, pending.label, pending.focusNodeId)
  }, [syncMutation])

  useEffect(() => {
    pendingSyncRef.current = null
    setPendingSync(null)
  }, [projectId])

  return { pendingSync, pendingSyncRef, syncMutation, retryPendingSync }
}
