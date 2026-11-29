import { Events } from '@wailsio/runtime'
import { ProjectService, WorkspaceService } from '../../bindings/audio-ui/internal/handler'
import type { ProjectSummary, WorkspaceSnapshotResult } from '../../bindings/audio-ui/internal/domain/entity'
import { eventData, isRecord } from './events'

export type WorkspaceChangedEvent = {
  projectId: string
  revision: number
  reason: 'project' | 'graph' | 'pending' | 'run_lock'
  projectRevision: number
}

export type WorkspaceStatus = 'idle' | 'loading' | 'ready' | 'error'

function isWorkspaceChangedEvent(value: unknown): value is WorkspaceChangedEvent {
  if (!isRecord(value)) return false
  return typeof value.projectId === 'string'
    && typeof value.revision === 'number' && Number.isInteger(value.revision)
    && (value.reason === 'project' || value.reason === 'graph' || value.reason === 'pending' || value.reason === 'run_lock')
    && typeof value.projectRevision === 'number' && Number.isInteger(value.projectRevision)
}

export function decodeWorkspaceChangedEvent(payload: unknown): WorkspaceChangedEvent | null {
  const event = eventData(payload)
  return isWorkspaceChangedEvent(event) ? event : null
}

export async function getWorkspaceSnapshot(): Promise<WorkspaceSnapshotResult> {
  return await WorkspaceService.GetWorkspaceSnapshot()
}

export async function listProjects(): Promise<ProjectSummary[]> {
  return (await ProjectService.ListProjects()) ?? []
}

export async function newProject(name: string) {
  return await ProjectService.NewProject(name)
}

export async function openProject(id: string) {
  return await ProjectService.OpenProject(id)
}

export function subscribeWorkspaceEvents(handler: (event: WorkspaceChangedEvent) => void): () => void {
  return Events.On('workspace:changed', (payload: unknown) => {
    const event = decodeWorkspaceChangedEvent(payload)
    if (event) handler(event)
  })
}
