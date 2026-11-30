import { afterEach, describe, expect, it } from 'vitest'
import { MediaTaskStatus, NodeType } from '../../bindings/audio-ui/internal/domain/valueobject'
import {
  isMediaTaskActiveStatus,
  selectHasActiveMediaTask,
  selectLatestTaskForNode,
  useMediaTaskStore,
} from './mediaTaskStore'

describe('mediaTaskStore', () => {
  afterEach(() => {
    useMediaTaskStore.getState().clear()
  })

  it('tracks active tasks and prevents out-of-order downgrade after terminal status', () => {
    const store = useMediaTaskStore.getState()
    store.upsertTask({
      id: 'mt_1',
      projectId: 'p_1',
      nodeId: 'n_vg',
      nodeType: NodeType.NodeTypeVideoGen,
      provider: 'seedance',
      model: 'doubao-seedance-1-5-pro-251215',
      status: MediaTaskStatus.MediaTaskRunning,
      createdAt: '2026-11-30T00:00:01Z',
      updatedAt: '2026-11-30T00:00:02Z',
    })
    expect(selectHasActiveMediaTask(useMediaTaskStore.getState())).toBe(true)
    expect(isMediaTaskActiveStatus(MediaTaskStatus.MediaTaskDownloading)).toBe(true)

    store.applyTaskEvent({
      projectId: 'p_1',
      taskId: 'mt_1',
      nodeId: 'n_vg',
      status: MediaTaskStatus.MediaTaskSucceeded,
      assetVersion: 1,
      updatedAt: '2026-11-30T00:00:10Z',
    })
    expect(selectHasActiveMediaTask(useMediaTaskStore.getState())).toBe(false)

    // Out-of-order stale running event must not overwrite succeeded terminal state.
    store.applyTaskEvent({
      projectId: 'p_1',
      taskId: 'mt_1',
      nodeId: 'n_vg',
      status: MediaTaskStatus.MediaTaskRunning,
      updatedAt: '2026-11-30T00:00:05Z',
    })
    const latest = selectLatestTaskForNode('n_vg', 'p_1')(useMediaTaskStore.getState())
    expect(latest?.status).toBe(MediaTaskStatus.MediaTaskSucceeded)
    expect(latest?.assetVersion).toBe(1)
  })

  it('prevents stale active-state downgrade and cross-project upsert pollution', () => {
    const store = useMediaTaskStore.getState()
    store.upsertTask({
      id: 'mt_active',
      projectId: 'p_new',
      nodeId: 'n_vg',
      nodeType: NodeType.NodeTypeVideoGen,
      provider: 'seedance',
      model: 'doubao-seedance-1-5-pro-251215',
      status: MediaTaskStatus.MediaTaskDownloading,
      createdAt: '2026-11-30T00:00:01Z',
      updatedAt: '2026-11-30T00:00:10Z',
    })

    // Older queued snapshot from listMediaTasks must not overwrite newer downloading state.
    store.setProjectTasks('p_new', [
      {
        id: 'mt_active',
        projectId: 'p_new',
        nodeId: 'n_vg',
        nodeType: NodeType.NodeTypeVideoGen,
        provider: 'seedance',
        model: 'doubao-seedance-1-5-pro-251215',
        status: MediaTaskStatus.MediaTaskQueued,
        createdAt: '2026-11-30T00:00:01Z',
        updatedAt: '2026-11-30T00:00:03Z',
      },
    ])
    expect(selectLatestTaskForNode('n_vg', 'p_new')(useMediaTaskStore.getState())?.status).toBe(
      MediaTaskStatus.MediaTaskDownloading,
    )

    // Older queued event must not overwrite newer downloading state.
    store.applyTaskEvent({
      projectId: 'p_new',
      taskId: 'mt_active',
      nodeId: 'n_vg',
      status: MediaTaskStatus.MediaTaskQueued,
      updatedAt: '2026-11-30T00:00:04Z',
    })
    expect(selectLatestTaskForNode('n_vg', 'p_new')(useMediaTaskStore.getState())?.status).toBe(
      MediaTaskStatus.MediaTaskDownloading,
    )

    // Late upsert from a previous project must be ignored.
    store.upsertTask({
      id: 'mt_old',
      projectId: 'p_old',
      nodeId: 'n_old',
      nodeType: NodeType.NodeTypeVideoGen,
      provider: 'seedance',
      model: 'doubao-seedance-1-5-pro-251215',
      status: MediaTaskStatus.MediaTaskRunning,
      createdAt: '2026-11-30T00:00:01Z',
      updatedAt: '2026-11-30T00:00:05Z',
    })
    const state = useMediaTaskStore.getState()
    expect(state.projectId).toBe('p_new')
    expect(state.tasksById.mt_old).toBeUndefined()
    expect(state.tasksById.mt_active?.status).toBe(MediaTaskStatus.MediaTaskDownloading)
  })
})
