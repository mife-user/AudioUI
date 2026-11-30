import { describe, expect, it } from 'vitest'
import { MediaTaskStatus } from '../../bindings/audio-ui/internal/domain/valueobject'
import { buildNodeMediaUrl, decodeMediaTaskEvent, type MediaTaskEvent } from './mediagen'

const validEvent: MediaTaskEvent = {
  projectId: 'p_demo',
  taskId: 'mt_01',
  nodeId: 'n_vg_01',
  status: MediaTaskStatus.MediaTaskRunning,
  providerTaskId: 'cgt-123',
  updatedAt: '2026-11-30T00:00:00Z',
}

describe('mediagen api helpers', () => {
  it('accepts direct and Wails-wrapped mediagen:task events', () => {
    expect(decodeMediaTaskEvent(validEvent)).toEqual(validEvent)
    expect(decodeMediaTaskEvent({ name: 'mediagen:task', data: validEvent })).toEqual(validEvent)
  })

  it.each([
    null,
    { data: null },
    { ...validEvent, projectId: '' },
    { ...validEvent, taskId: undefined },
    { ...validEvent, nodeId: 123 },
    { ...validEvent, status: 'bogus' },
    { ...validEvent, updatedAt: undefined },
  ])('rejects malformed mediagen:task payload', (payload) => {
    expect(decodeMediaTaskEvent(payload)).toBeNull()
  })

  it('builds project-scoped node media URLs without exposing physical paths', () => {
    const url = buildNodeMediaUrl('p_demo', 'n_vid', 2, 'sha256:abc', 'last_thumb')
    expect(url).toBe('/__audioui__/media?projectId=p_demo&nodeId=n_vid&version=2&asset=last_thumb&v=sha256%3Aabc')
  })
})
