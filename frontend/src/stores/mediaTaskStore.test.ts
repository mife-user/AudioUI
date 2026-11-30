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
})
