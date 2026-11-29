import { describe, expect, it } from 'vitest'
import { eventData, isRecord } from './events'

describe('Wails event payload helpers', () => {
  it('unwraps Wails event data and accepts raw payloads', () => {
    const data = { projectId: 'p_demo' }
    expect(eventData({ name: 'workspace:changed', data })).toBe(data)
    expect(eventData(data)).toBe(data)
  })

  it('distinguishes event records from malformed payloads', () => {
    expect(isRecord({ projectId: 'p_demo' })).toBe(true)
    expect(isRecord(null)).toBe(false)
    expect(isRecord([])).toBe(false)
  })
})
