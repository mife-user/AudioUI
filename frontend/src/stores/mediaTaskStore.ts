import { create } from 'zustand'
import type { MediaTaskSummary } from '../../bindings/audio-ui/internal/domain/entity'
import {
  MediaTaskStatus,
  NodeType,
  type ProviderCredentialStatus,
  type SeedanceModelSpec,
} from '../../bindings/audio-ui/internal/domain/valueobject'
import type { MediaTaskEvent } from '../api/mediagen'

export type MediaTaskStoreState = {
  projectId: string | null
  tasksById: Record<string, MediaTaskSummary>
  models: SeedanceModelSpec[]
  credentialStatus: ProviderCredentialStatus | null
  setModels: (models: SeedanceModelSpec[]) => void
  setCredentialStatus: (status: ProviderCredentialStatus | null) => void
  setProjectTasks: (projectId: string | null, tasks: MediaTaskSummary[]) => void
  upsertTask: (task: MediaTaskSummary) => void
  applyTaskEvent: (event: MediaTaskEvent) => void
  clear: () => void
}

export function isMediaTaskActiveStatus(status: MediaTaskStatus | string | undefined): boolean {
  return status === MediaTaskStatus.MediaTaskSubmitting
    || status === MediaTaskStatus.MediaTaskQueued
    || status === MediaTaskStatus.MediaTaskRunning
    || status === MediaTaskStatus.MediaTaskDownloading
    || status === MediaTaskStatus.MediaTaskVerifying
}

export function isMediaTaskTerminalStatus(status: MediaTaskStatus | string | undefined): boolean {
  return status === MediaTaskStatus.MediaTaskSucceeded
    || status === MediaTaskStatus.MediaTaskFailed
    || status === MediaTaskStatus.MediaTaskCanceled
}

function mediaTaskStatusRank(status: MediaTaskStatus | string | undefined): number {
  switch (status) {
    case MediaTaskStatus.MediaTaskSubmitting: return 1
    case MediaTaskStatus.MediaTaskQueued: return 2
    case MediaTaskStatus.MediaTaskRunning: return 3
    case MediaTaskStatus.MediaTaskDownloading: return 4
    case MediaTaskStatus.MediaTaskVerifying: return 5
    case MediaTaskStatus.MediaTaskSucceeded:
    case MediaTaskStatus.MediaTaskFailed:
    case MediaTaskStatus.MediaTaskCanceled:
      return 10
    default: return 0
  }
}

function shouldKeepExistingTask(
  existing: MediaTaskSummary | undefined,
  incomingStatus: MediaTaskStatus | string | undefined,
  incomingUpdatedAt?: string,
): boolean {
  if (!existing) return false
  if (isMediaTaskTerminalStatus(existing.status) && !isMediaTaskTerminalStatus(incomingStatus)) {
    return true
  }
  const existingTime = existing.updatedAt || existing.createdAt || ''
  const nextTime = incomingUpdatedAt || ''
  if (existingTime && nextTime) {
    if (nextTime < existingTime) return true
    if (nextTime === existingTime && mediaTaskStatusRank(incomingStatus) < mediaTaskStatusRank(existing.status)) {
      return true
    }
    return false
  }
  return mediaTaskStatusRank(incomingStatus) < mediaTaskStatusRank(existing.status)
}

export function selectHasActiveMediaTask(state: MediaTaskStoreState): boolean {
  return Object.values(state.tasksById).some((task) => isMediaTaskActiveStatus(task.status))
}

export function selectLatestTaskForNode(nodeId: string, projectId?: string | null) {
  return (state: MediaTaskStoreState): MediaTaskSummary | undefined => {
    if (projectId && state.projectId && state.projectId !== projectId) return undefined
    let latest: MediaTaskSummary | undefined
    for (const task of Object.values(state.tasksById)) {
      if (task.nodeId !== nodeId) continue
      if (projectId && task.projectId !== projectId) continue
      if (!latest) {
        latest = task
        continue
      }
      const leftActive = isMediaTaskActiveStatus(task.status)
      const rightActive = isMediaTaskActiveStatus(latest.status)
      if (leftActive !== rightActive) {
        if (leftActive) latest = task
        continue
      }
      if ((task.updatedAt || task.createdAt) >= (latest.updatedAt || latest.createdAt)) {
        latest = task
      }
    }
    return latest
  }
}

export const useMediaTaskStore = create<MediaTaskStoreState>((set) => ({
  projectId: null,
  tasksById: {},
  models: [],
  credentialStatus: null,
  setModels: (models) => set((current) => ({ ...current, models })),
  setCredentialStatus: (credentialStatus) => set((current) => ({ ...current, credentialStatus })),
  setProjectTasks: (projectId, tasks) => set((current) => {
    const nextTasks: Record<string, MediaTaskSummary> = {}
    for (const task of tasks) {
      if (projectId && task.projectId !== projectId) continue
      const existing = current.projectId === projectId ? current.tasksById[task.id] : undefined
      if (shouldKeepExistingTask(existing, task.status, task.updatedAt || task.createdAt)) {
        nextTasks[task.id] = existing!
      } else {
        nextTasks[task.id] = task
      }
    }
    if (current.projectId === projectId) {
      for (const existing of Object.values(current.tasksById)) {
        if (!nextTasks[existing.id] && isMediaTaskActiveStatus(existing.status)) {
          nextTasks[existing.id] = existing
        }
      }
    }
    return {
      ...current,
      projectId,
      tasksById: nextTasks,
    }
  }),
  upsertTask: (task) => set((current) => {
    if (current.projectId && current.projectId !== task.projectId) {
      return current
    }
    const base = current.projectId === task.projectId ? current.tasksById : {}
    const existing = base[task.id]
    if (shouldKeepExistingTask(existing, task.status, task.updatedAt || task.createdAt)) {
      return current
    }
    return {
      ...current,
      projectId: current.projectId ?? task.projectId,
      tasksById: { ...base, [task.id]: task },
    }
  }),
  applyTaskEvent: (event) => set((current) => {
    if (current.projectId && current.projectId !== event.projectId) return current
    const existing = current.tasksById[event.taskId]
    if (shouldKeepExistingTask(existing, event.status, event.updatedAt)) {
      return current
    }
    const next: MediaTaskSummary = existing
      ? {
          ...existing,
          status: event.status,
          providerTaskId: event.providerTaskId || existing.providerTaskId,
          assetVersion: event.assetVersion || existing.assetVersion,
          errorCode: event.errorCode ?? '',
          error: event.error ?? '',
          updatedAt: event.updatedAt,
          finishedAt: isMediaTaskTerminalStatus(event.status) ? event.updatedAt : existing.finishedAt,
        }
      : {
          id: event.taskId,
          projectId: event.projectId,
          nodeId: event.nodeId,
          nodeType: NodeType.NodeTypeVideoGen,
          provider: 'seedance',
          model: '',
          providerTaskId: event.providerTaskId,
          status: event.status,
          assetVersion: event.assetVersion,
          errorCode: event.errorCode,
          error: event.error,
          createdAt: event.updatedAt,
          updatedAt: event.updatedAt,
          finishedAt: isMediaTaskTerminalStatus(event.status) ? event.updatedAt : undefined,
        }
    return {
      ...current,
      projectId: current.projectId ?? event.projectId,
      tasksById: { ...current.tasksById, [event.taskId]: next },
    }
  }),
  clear: () => set((current) => ({
    ...current,
    projectId: null,
    tasksById: {},
  })),
}))
