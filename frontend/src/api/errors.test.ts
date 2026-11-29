import { describe, expect, it } from 'vitest'
import { errorMessage } from './errors'

describe('errorMessage', () => {
  it('preserves messages from Error instances and strings', () => {
    expect(errorMessage(new Error('BUSY'))).toBe('BUSY')
    expect(errorMessage('CONTEXT_CHANGED')).toBe('CONTEXT_CHANGED')
  })

  it('reads object messages and stringifies other values', () => {
    expect(errorMessage({ message: '读取失败' })).toBe('读取失败')
    expect(errorMessage({ message: 7 })).toBe('7')
    expect(errorMessage({ code: 'FAILED' })).toBe('[object Object]')
    expect(errorMessage(null)).toBe('null')
  })
})
