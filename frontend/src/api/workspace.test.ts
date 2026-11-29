import { describe, expect, it } from 'vitest'
import type { WorkspaceChangedEvent } from './workspace'
import { decodeWorkspaceChangedEvent } from './workspace'

const event: WorkspaceChangedEvent = {
  projectId: 'p_demo',
  revision: 4,
  reason: 'graph',
  projectRevision: 7,
}

describe('decodeWorkspaceChangedEvent', () => {
  it('accepts direct and Wails-wrapped workspace events', () => {
    expect(decodeWorkspaceChangedEvent(event)).toEqual(event)
    expect(decodeWorkspaceChangedEvent({ name: 'workspace:changed', data: event })).toEqual(event)
  })

  it.each([
    null,
    { data: null },
    { ...event, projectId: undefined },
    { ...event, revision: '4' },
    { ...event, reason: 'unknown' },
    { ...event, projectRevision: 7.5 },
  ])('rejects malformed workspace event payloads', (payload) => {
    expect(decodeWorkspaceChangedEvent(payload)).toBeNull()
  })
})
