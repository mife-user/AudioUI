import { describe, expect, it } from 'vitest'
import type { RunEvent } from './runs'
import { decodeRunEvent } from './runs'

const event: RunEvent = {
  v: 1,
  seq: 3,
  runId: 'r_demo',
  projectId: 'p_demo',
  treeId: '',
  chainId: 'c_n_agent',
  nodeId: 'n_agent',
  chainPath: null,
  type: 'status',
}

describe('decodeRunEvent', () => {
  it('accepts direct and Wails-wrapped run events, including a null DAG chain path', () => {
    expect(decodeRunEvent(event)).toEqual(event)
    expect(decodeRunEvent({ name: 'run:status', data: event })).toEqual(event)
  })

  it.each([
    null,
    { data: null },
    { ...event, projectId: undefined },
    { ...event, seq: '3' },
    { ...event, type: 'unknown' },
    { ...event, chainPath: ['n_topic', 2] },
  ])('rejects malformed run event payloads', (payload) => {
    expect(decodeRunEvent(payload)).toBeNull()
  })
})
