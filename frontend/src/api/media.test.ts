import { describe, expect, it } from 'vitest'
import { FALLBACK_EDGE_TTS_VOICES } from './media'
import { buildNodeMediaUrl } from './mediagen'

describe('media API helpers', () => {
  it('provides curated built-in Edge Neural TTS voices', () => {
    expect(FALLBACK_EDGE_TTS_VOICES.length).toBeGreaterThanOrEqual(8)
    expect(FALLBACK_EDGE_TTS_VOICES[0]?.id).toBe('zh-CN-XiaoxiaoNeural')
  })

  it('builds authorized media URLs for audio primary stream and srt subtitle', () => {
    expect(buildNodeMediaUrl('p_1', 'n_audio', 2, 'sha256:bundle2', 'primary')).toBe(
      '/__audioui__/media?projectId=p_1&nodeId=n_audio&version=2&asset=primary&v=sha256%3Abundle2',
    )
    expect(buildNodeMediaUrl('p_1', 'n_audio', 2, 'sha256:bundle2', 'srt')).toBe(
      '/__audioui__/media?projectId=p_1&nodeId=n_audio&version=2&asset=srt&v=sha256%3Abundle2',
    )
  })
})
