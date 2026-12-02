import {
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
} from 'react'
import { createPortal } from 'react-dom'
import { Handle, Position, type NodeProps } from '@xyflow/react'
import type {
  AssetVersion,
  AssetVersionDetail,
  AudioSynthesisPreview,
  Node,
  NodeParams,
} from '../../bindings/audio-ui/internal/domain/entity'
import {
  AudioAlignMode,
  AudioOutputFormat,
  AudioSourceMode,
  TimingAlignSource,
  TimingGranularity,
  type EdgeTTSVoiceSpec,
  type TimingManifest,
} from '../../bindings/audio-ui/internal/domain/valueobject'
import { FALLBACK_EDGE_TTS_VOICES, mediaAPI as defaultMediaAPI } from '../api/media'
import { buildNodeMediaUrl, mediaGenAPI as defaultMediaGenAPI } from '../api/mediagen'
import { isMultimodalNodeType, nodeHandleLayoutKey, type CanvasFlowNode } from './flowModel'
import { NodeCollapseControl, NodeResizeHandles, NodeSizeControl } from './NodeLayoutControls'
import { useMeasuredNodeHandles } from './useMeasuredNodeHandles'

const PARAM_SAVE_DEBOUNCE_MS = 320
const CUSTOM_VOICE_SELECT_VALUE = '__custom_edge_voice__'
const EDGE_VOICE_PATTERN = /^[a-z]{2,3}-[A-Z]{2,4}-[A-Za-z0-9]+Neural$/
const OPENAI_VOICES = ['alloy', 'echo', 'fable', 'onyx', 'nova', 'shimmer'] as const

type AudioDraft = {
  mode: AudioSourceMode
  provider: 'edge_tts' | 'openai_tts'
  model: string
  voice: string
  speed: string
  pitchHz: string
  volumePct: string
  format: AudioOutputFormat
  language: string
  baseUrl: string
  alignMode: AudioAlignMode
  extractBeat: boolean
  asrModel: string
  asrBaseUrl: string
  instruction: string
}

type AudioBundleManifestPayload = {
  mediaArtifactId: string
  timingArtifactId: string
  srtArtifactId: string
  sourceMode: string
  provider?: string
  model?: string
  voice?: string
  format: string
  mimeType: string
  durationMs: number
  sizeBytes: number
  originalFilename?: string
}

type AssetReadState = {
  status: 'loading' | 'ready' | 'error'
  detail?: AssetVersionDetail
  timing?: TimingManifest
  error?: string
}

type SaveState = 'saved' | 'dirty' | 'saving' | 'error' | 'sync'

function messageOf(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

function versionKey(projectId: string, nodeId: string, version: AssetVersion): string {
  return `${projectId}:${nodeId}:${version.n}:${version.artifactId}`
}

function parseAudioBundleManifest(payload: string): AudioBundleManifestPayload | null {
  try {
    const raw: unknown = JSON.parse(payload)
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null
    const obj = raw as Record<string, unknown>
    if (typeof obj.mediaArtifactId !== 'string' || typeof obj.durationMs !== 'number') return null
    return {
      mediaArtifactId: obj.mediaArtifactId,
      timingArtifactId: typeof obj.timingArtifactId === 'string' ? obj.timingArtifactId : '',
      srtArtifactId: typeof obj.srtArtifactId === 'string' ? obj.srtArtifactId : '',
      sourceMode: typeof obj.sourceMode === 'string' ? obj.sourceMode : '',
      provider: typeof obj.provider === 'string' ? obj.provider : undefined,
      model: typeof obj.model === 'string' ? obj.model : undefined,
      voice: typeof obj.voice === 'string' ? obj.voice : undefined,
      format: typeof obj.format === 'string' ? obj.format : '',
      mimeType: typeof obj.mimeType === 'string' ? obj.mimeType : '',
      durationMs: obj.durationMs,
      sizeBytes: typeof obj.sizeBytes === 'number' ? obj.sizeBytes : 0,
      originalFilename: typeof obj.originalFilename === 'string' ? obj.originalFilename : undefined,
    }
  } catch {
    return null
  }
}

function formatBytes(bytes: number): string {
  if (bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

function formatMs(ms: number): string {
  const safe = Math.max(0, Math.round(ms))
  const minutes = Math.floor(safe / 60000)
  const seconds = Math.floor((safe % 60000) / 1000)
  const millis = safe % 1000
  return `${String(minutes).padStart(2, '0')}:${String(seconds).padStart(2, '0')}.${String(millis).padStart(3, '0')}`
}

function alignSourceLabel(source: TimingAlignSource | string | undefined): string {
  switch (source) {
    case TimingAlignSource.TimingAlignEdgeTTSBoundary: return 'Edge 词级边界'
    case TimingAlignSource.TimingAlignWhisperCLI: return '本地 Whisper CLI'
    case TimingAlignSource.TimingAlignCloudASR: return '云端 Whisper ASR'
    case TimingAlignSource.TimingAlignSRTImport: return 'SRT 字幕导入'
    case TimingAlignSource.TimingAlignSilenceSplit: return 'FFmpeg 静音切分'
    case TimingAlignSource.TimingAlignEstimatedProportional: return '按字重估算'
    default: return '时间轴'
  }
}

function granularityLabel(gran: TimingGranularity | string | undefined): string {
  switch (gran) {
    case TimingGranularity.TimingGranularityWord: return '词级'
    case TimingGranularity.TimingGranularitySegment: return '句级'
    case TimingGranularity.TimingGranularityDurationOnly: return '仅时长'
    default: return ''
  }
}

function isVersionedSourceType(type: Node['type']): boolean {
  return type === 'script' || isMultimodalNodeType(type)
}

function scheduleFocus(callback: () => void): void {
  if (typeof window.requestAnimationFrame === 'function') {
    window.requestAnimationFrame(callback)
  } else {
    window.setTimeout(callback, 0)
  }
}

function draftFromNode(node: Node): AudioDraft {
  const aud = node.params?.audio
  const mode = aud?.mode === AudioSourceMode.AudioSourceLocalImport
    ? AudioSourceMode.AudioSourceLocalImport
    : AudioSourceMode.AudioSourceTTS
  const provider: 'edge_tts' | 'openai_tts' = aud?.provider === 'openai_tts' ? 'openai_tts' : 'edge_tts'
  const defaultVoice = provider === 'openai_tts' ? 'alloy' : 'zh-CN-XiaoxiaoNeural'
  const defaultModel = provider === 'openai_tts' ? 'tts-1' : 'edge-neural'
  const format = provider === 'edge_tts'
    ? AudioOutputFormat.AudioFormatMP3
    : (aud?.format || AudioOutputFormat.AudioFormatMP3)
  return {
    mode,
    provider,
    model: aud?.model?.trim() || defaultModel,
    voice: aud?.voice?.trim() || defaultVoice,
    speed: aud?.speed ? String(aud.speed) : '1',
    pitchHz: aud?.pitchHz !== undefined ? String(aud.pitchHz) : '0',
    volumePct: aud?.volumePct !== undefined ? String(aud.volumePct) : '0',
    format,
    language: aud?.language ?? '',
    baseUrl: aud?.baseUrl ?? '',
    alignMode: aud?.alignMode || AudioAlignMode.AudioAlignAuto,
    extractBeat: Boolean(aud?.extractBeat),
    asrModel: aud?.asrModel ?? '',
    asrBaseUrl: aud?.asrBaseUrl ?? '',
    instruction: node.params?.instruction ?? '',
  }
}

function validateHTTPSUrl(raw: string, label: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'https:') return `${label} 必须使用 https:// 协议。`
    if (parsed.username || parsed.password || parsed.search || parsed.hash) {
      return `${label} 不得包含凭据、查询参数或锚点。`
    }
    return ''
  } catch {
    return `${label} URL 格式无效。`
  }
}

function draftError(draft: AudioDraft): string {
  const speed = Number(draft.speed)
  if (!Number.isFinite(speed) || speed < 0.5 || speed > 2.0) {
    return '语速须在 0.5 到 2.0 之间。'
  }
  const pitch = Number(draft.pitchHz)
  if (!Number.isInteger(pitch) || pitch < -50 || pitch > 50) {
    return '音调偏移须为 -50 到 50 的整数 Hz。'
  }
  const vol = Number(draft.volumePct)
  if (!Number.isInteger(vol) || vol < -50 || vol > 50) {
    return '音量偏移须为 -50 到 50 的整数百分比。'
  }
  if (draft.mode === AudioSourceMode.AudioSourceTTS && draft.provider === 'edge_tts') {
    if (!EDGE_VOICE_PATTERN.test(draft.voice.trim())) {
      return 'Edge 音色须符合 <locale>-<Name>Neural 格式（如 zh-CN-XiaoxiaoNeural）。'
    }
  }
  if (draft.baseUrl.trim()) {
    const err = validateHTTPSUrl(draft.baseUrl, 'TTS BaseURL')
    if (err) return err
  }
  if (draft.asrBaseUrl.trim()) {
    const err = validateHTTPSUrl(draft.asrBaseUrl, 'ASR BaseURL')
    if (err) return err
  }
  return ''
}

function paramsFromDraft(draft: AudioDraft): NodeParams {
  const speed = Number(draft.speed)
  const pitchHz = Number(draft.pitchHz)
  const volumePct = Number(draft.volumePct)
  const isOpenAITTS = draft.mode === AudioSourceMode.AudioSourceTTS && draft.provider === 'openai_tts'
  const format = draft.provider === 'edge_tts' && draft.mode === AudioSourceMode.AudioSourceTTS
    ? AudioOutputFormat.AudioFormatMP3
    : draft.format
  return {
    instruction: draft.instruction,
    audio: {
      mode: draft.mode,
      provider: draft.provider,
      model: draft.model.trim() || (draft.provider === 'openai_tts' ? 'tts-1' : 'edge-neural'),
      voice: draft.voice.trim() || (draft.provider === 'openai_tts' ? 'alloy' : 'zh-CN-XiaoxiaoNeural'),
      speed: Number.isFinite(speed) ? speed : 1.0,
      pitchHz: isOpenAITTS ? 0 : (Number.isInteger(pitchHz) ? pitchHz : 0),
      volumePct: isOpenAITTS ? 0 : (Number.isInteger(volumePct) ? volumePct : 0),
      format,
      language: draft.language.trim() || undefined,
      baseUrl: draft.baseUrl.trim() || undefined,
      alignMode: draft.alignMode,
      extractBeat: draft.extractBeat,
      asrModel: draft.asrModel.trim() || undefined,
      asrBaseUrl: draft.asrBaseUrl.trim() || undefined,
    },
  }
}

export const AudioNode = memo(function AudioNode({ id, data, selected }: NodeProps<CanvasFlowNode>) {
  const {
    node,
    projectId = '',
    runningLocked,
    pathHighlighted,
    mutationsDisabled,
    paramsEditingDisabled = mutationsDisabled,
    incomingSlotEdges = [],
    mediaAPI = defaultMediaAPI,
    mediaGenAPI = defaultMediaGenAPI,
    onGetNodeAssetVersion,
    onUpdateNodeParams,
    onRegisterNodeDraftFlush,
    onFlushUpstreamPrompts,
    onSyncGraphReceipt,
  } = data

  const requiredHandles = [
    { id: 'audio-input', type: 'target' as const },
    { id: 'audio-output', type: 'source' as const },
  ]
  useMeasuredNodeHandles(id, nodeHandleLayoutKey('audio', data), projectId, requiredHandles, data.onNodeHandlesMeasured)

  const [voices, setVoices] = useState<EdgeTTSVoiceSpec[]>(FALLBACK_EDGE_TTS_VOICES)
  const [draft, setDraft] = useState<AudioDraft>(() => draftFromNode(node))
  const [dirty, setDirty] = useState(false)
  const [saveState, setSaveState] = useState<SaveState>('saved')
  const [saveError, setSaveError] = useState('')
  const draftRef = useRef(draft)
  draftRef.current = draft
  const dirtyRef = useRef(dirty)
  dirtyRef.current = dirty
  const saveTimerRef = useRef<number | null>(null)
  const saveSeqRef = useRef(0)
  const inFlightSaveRef = useRef<Promise<boolean> | null>(null)
  const scopeRef = useRef(`${projectId}:${id}`)
  scopeRef.current = `${projectId}:${id}`

  const versions = node.assetVersions ?? []
  const latestVersion = versions[versions.length - 1]
  const [selectedVersionNum, setSelectedVersionNum] = useState<number | null>(latestVersion?.n ?? null)
  const prevVersionCount = useRef(versions.length)
  const [reads, setReads] = useState<Record<string, AssetReadState>>({})
  const readsRef = useRef(reads)
  readsRef.current = reads
  const inFlightReads = useRef(new Set<string>())

  const audioRef = useRef<HTMLAudioElement>(null)
  const [currentTimeMs, setCurrentTimeMs] = useState(0)
  const [mediaLoadError, setMediaLoadError] = useState('')
  const [mediaReloadNonce, setMediaReloadNonce] = useState(0)

  const [localAudioPath, setLocalAudioPath] = useState('')
  const [localSubtitlePath, setLocalSubtitlePath] = useState('')
  const [busyOp, setBusyOp] = useState<'preview' | 'synthesize' | 'import' | 'realign' | null>(null)
  const [opError, setOpError] = useState('')

  const [previewDialog, setPreviewDialog] = useState<AudioSynthesisPreview | null>(null)
  const [inlineKeyInput, setInlineKeyInput] = useState('')
  const [inlineKeySaving, setInlineKeySaving] = useState(false)
  const [inlineKeyError, setInlineKeyError] = useState('')
  const [asrKeyInput, setAsrKeyInput] = useState('')
  const [asrKeySaving, setAsrKeySaving] = useState(false)
  const [asrKeyNotice, setAsrKeyNotice] = useState('')
  const previewTriggerRef = useRef<HTMLButtonElement>(null)
  const dialogCancelRef = useRef<HTMLButtonElement>(null)

  const nodeSignature = JSON.stringify({
    instruction: node.params?.instruction ?? '',
    audio: node.params?.audio ?? null,
  })

  useEffect(() => {
    let active = true
    void mediaAPI.listEdgeTTSVoices().then((items) => {
      if (active && items && items.length > 0) setVoices(items)
    }).catch(() => undefined)
    return () => { active = false }
  }, [mediaAPI])

  useEffect(() => {
    if (saveTimerRef.current !== null) {
      window.clearTimeout(saveTimerRef.current)
      saveTimerRef.current = null
    }
    setDraft(draftFromNode(node))
    setDirty(false)
    setSaveState('saved')
    setSaveError('')
    setReads({})
    inFlightReads.current.clear()
    setOpError('')
    setMediaLoadError('')
    setCurrentTimeMs(0)
    setPreviewDialog(null)
    setSelectedVersionNum(latestVersion?.n ?? null)
    prevVersionCount.current = versions.length
  }, [projectId, id])

  useEffect(() => {
    if (!dirtyRef.current && !inFlightSaveRef.current) {
      setDraft(draftFromNode(node))
    }
  }, [nodeSignature])

  useEffect(() => {
    if (versions.length > prevVersionCount.current && latestVersion) {
      setSelectedVersionNum(latestVersion.n)
    } else if (selectedVersionNum !== null && !versions.some((ver) => ver.n === selectedVersionNum)) {
      setSelectedVersionNum(latestVersion?.n ?? null)
    } else if (selectedVersionNum === null && latestVersion) {
      setSelectedVersionNum(latestVersion.n)
    }
    prevVersionCount.current = versions.length
  }, [latestVersion, selectedVersionNum, versions])

  const previewVersion = (selectedVersionNum !== null
    ? versions.find((ver) => ver.n === selectedVersionNum)
    : undefined) ?? latestVersion

  const validationError = useMemo(() => draftError(draft), [draft])

  const persistDraft = useCallback(async (targetDraft: AudioDraft): Promise<boolean> => {
    if (!onUpdateNodeParams || !projectId) return true
    const errText = draftError(targetDraft)
    if (errText) {
      setSaveState('error')
      setSaveError(errText)
      return false
    }
    const seq = ++saveSeqRef.current
    const requestScope = `${projectId}:${id}`
    setSaveState('saving')
    setSaveError('')
    const promise = (async () => {
      try {
        const synced = await onUpdateNodeParams(id, node.title, paramsFromDraft(targetDraft), projectId)
        if (scopeRef.current !== requestScope) return false
        if (saveSeqRef.current === seq) {
          setDirty(false)
          dirtyRef.current = false
          setSaveState(synced === false ? 'sync' : 'saved')
        }
        return synced !== false
      } catch (failure) {
        if (scopeRef.current === requestScope) {
          setSaveState('error')
          setSaveError(`保存参数失败：${messageOf(failure)}`)
        }
        return false
      } finally {
        if (saveSeqRef.current === seq) {
          inFlightSaveRef.current = null
        }
      }
    })()
    inFlightSaveRef.current = promise
    return promise
  }, [id, node.title, onUpdateNodeParams, projectId])

  const flushDraft = useCallback(async (): Promise<boolean> => {
    if (saveTimerRef.current !== null) {
      window.clearTimeout(saveTimerRef.current)
      saveTimerRef.current = null
    }
    if (inFlightSaveRef.current) {
      const ok = await inFlightSaveRef.current
      if (!ok) return false
    }
    if (!dirtyRef.current) return true
    return persistDraft(draftRef.current)
  }, [persistDraft])

  useEffect(() => {
    if (!onRegisterNodeDraftFlush || !projectId) return
    return onRegisterNodeDraftFlush(id, projectId, flushDraft)
  }, [flushDraft, id, onRegisterNodeDraftFlush, projectId])

  useEffect(() => () => {
    if (saveTimerRef.current !== null) window.clearTimeout(saveTimerRef.current)
  }, [])

  const updateDraft = useCallback((updater: (prev: AudioDraft) => AudioDraft) => {
    setDraft((prev) => {
      const next = updater(prev)
      draftRef.current = next
      setDirty(true)
      dirtyRef.current = true
      setSaveState('dirty')
      setSaveError('')
      if (saveTimerRef.current !== null) window.clearTimeout(saveTimerRef.current)
      if (!draftError(next)) {
        saveTimerRef.current = window.setTimeout(() => {
          saveTimerRef.current = null
          void persistDraft(draftRef.current)
        }, PARAM_SAVE_DEBOUNCE_MS)
      }
      return next
    })
  }, [persistDraft])

  const loadVersion = useCallback((version: AssetVersion, retry = false) => {
    const key = versionKey(projectId, id, version)
    if (!retry && (readsRef.current[key]?.status === 'ready' || readsRef.current[key]?.status === 'loading' || inFlightReads.current.has(key))) {
      return
    }
    if (!onGetNodeAssetVersion || !projectId) {
      setReads((current) => ({ ...current, [key]: { status: 'error', error: '音频版本读取接口不可用。' } }))
      return
    }
    inFlightReads.current.add(key)
    setReads((current) => ({ ...current, [key]: { status: 'loading' } }))
    const requestScope = `${projectId}:${id}`
    void Promise.all([
      onGetNodeAssetVersion(id, version.n, projectId),
      mediaAPI.getNodeTiming({ projectId, nodeId: id, version: version.n }),
    ]).then(([detail, timing]) => {
      if (scopeRef.current !== requestScope) return
      if (detail.nodeId !== id || detail.version.n !== version.n || detail.version.artifactId !== version.artifactId) {
        throw new Error('返回的音频版本与请求不匹配。')
      }
      setReads((current) => ({ ...current, [key]: { status: 'ready', detail, timing } }))
    }).catch((failure: unknown) => {
      if (scopeRef.current !== requestScope) return
      setReads((current) => ({ ...current, [key]: { status: 'error', error: messageOf(failure) } }))
    }).finally(() => inFlightReads.current.delete(key))
  }, [id, mediaAPI, onGetNodeAssetVersion, projectId])

  useEffect(() => {
    setMediaLoadError('')
    setCurrentTimeMs(0)
  }, [projectId, id, previewVersion?.n, previewVersion?.artifactId])

  useEffect(() => {
    if (previewVersion) loadVersion(previewVersion)
  }, [previewVersion?.n, previewVersion?.artifactId, loadVersion])

  useEffect(() => {
    if (previewDialog) {
      scheduleFocus(() => dialogCancelRef.current?.focus())
    }
  }, [previewDialog])

  const previewKey = previewVersion ? versionKey(projectId, id, previewVersion) : ''
  const previewRead = previewKey ? reads[previewKey] : undefined
  const previewBundle = previewRead?.status === 'ready' && previewRead.detail
    ? parseAudioBundleManifest(previewRead.detail.payload)
    : null
  const previewTiming = previewRead?.status === 'ready' ? previewRead.timing : undefined

  const unboundVersionEdges = incomingSlotEdges.filter(
    (edge) => isVersionedSourceType(edge.sourceType) && edge.sourceVersion < 1,
  )
  const fieldsDisabled = runningLocked || node.locked || paramsEditingDisabled || busyOp !== null
  const opDisabled = runningLocked || node.locked || mutationsDisabled || busyOp !== null

  const statusText = runningLocked
    ? '运行中 · 只读'
    : busyOp === 'synthesize'
      ? '合成中…'
      : busyOp === 'import'
        ? '导入对齐中…'
        : busyOp === 'realign'
          ? '重新对齐中…'
          : node.stale
            ? '上游已变化'
            : latestVersion
              ? `v${latestVersion.n}`
              : '空音频'

  const isCustomEdgeVoice = draft.provider === 'edge_tts' && !voices.some((v) => v.id === draft.voice)

  function closePreviewDialog() {
    setPreviewDialog(null)
    setInlineKeyInput('')
    setInlineKeyError('')
    scheduleFocus(() => previewTriggerRef.current?.focus())
  }

  function handleDialogKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      closePreviewDialog()
    }
  }

  async function handleOpenSynthesisPreview() {
    if (opDisabled || !projectId || validationError) return
    setBusyOp('preview')
    setOpError('')
    try {
      if (onFlushUpstreamPrompts) {
        const upOK = await onFlushUpstreamPrompts(id, projectId)
        if (!upOK) {
          setOpError('上游提示词尚未同步完成，请稍后重试。')
          return
        }
      }
      const savedOK = await flushDraft()
      if (!savedOK) {
        setOpError('节点参数保存未完成，请先修正参数或重试同步。')
        return
      }
      const preview = await mediaAPI.previewAudioSynthesis({ projectId, nodeId: id })
      if (scopeRef.current !== `${projectId}:${id}`) return
      setPreviewDialog(preview)
    } catch (failure) {
      if (scopeRef.current === `${projectId}:${id}`) {
        setOpError(`预检失败：${messageOf(failure)}`)
      }
    } finally {
      if (scopeRef.current === `${projectId}:${id}`) setBusyOp(null)
    }
  }

  async function handleInlineSaveTTSKey() {
    const trimmed = inlineKeyInput.trim()
    if (!trimmed || inlineKeySaving || !previewDialog) return
    setInlineKeySaving(true)
    setInlineKeyError('')
    try {
      await mediaGenAPI.setProviderAPIKey({ provider: 'openai_tts', apiKey: trimmed })
      setInlineKeyInput('')
      setPreviewDialog({ ...previewDialog, credentialConfigured: true })
    } catch (failure) {
      setInlineKeyError(`保存密钥失败：${messageOf(failure)}`)
    } finally {
      setInlineKeySaving(false)
    }
  }

  async function handleConfirmSynthesize() {
    if (!previewDialog || !projectId || busyOp !== null) return
    setBusyOp('synthesize')
    setOpError('')
    try {
      const receipt = await mediaAPI.synthesizeAudio({ projectId, nodeId: id })
      if (scopeRef.current !== `${projectId}:${id}`) return
      setPreviewDialog(null)
      if (onSyncGraphReceipt) await onSyncGraphReceipt(receipt, '生成配音')
    } catch (failure) {
      if (scopeRef.current === `${projectId}:${id}`) {
        setOpError(`配音合成失败：${messageOf(failure)}`)
      }
    } finally {
      if (scopeRef.current === `${projectId}:${id}`) setBusyOp(null)
    }
  }

  async function handleBrowseAudio() {
    if (opDisabled || !mediaAPI.pickLocalAudioFile) return
    setOpError('')
    try {
      const picked = await mediaAPI.pickLocalAudioFile()
      if (picked) setLocalAudioPath(picked)
    } catch (failure) {
      setOpError(`打开音频文件选择器失败：${messageOf(failure)}`)
    }
  }

  async function handleBrowseSubtitle() {
    if (opDisabled || !mediaAPI.pickLocalSubtitleFile) return
    setOpError('')
    try {
      const picked = await mediaAPI.pickLocalSubtitleFile()
      if (picked) setLocalSubtitlePath(picked)
    } catch (failure) {
      setOpError(`打开字幕文件选择器失败：${messageOf(failure)}`)
    }
  }

  async function handleInlineSaveASRKey() {
    const trimmed = asrKeyInput.trim()
    if (!trimmed || asrKeySaving) return
    setAsrKeySaving(true)
    setAsrKeyNotice('')
    setOpError('')
    try {
      const status = await mediaGenAPI.setProviderAPIKey({ provider: 'openai_asr', apiKey: trimmed })
      setAsrKeyInput('')
      setAsrKeyNotice(`已保存 openai_asr 密钥（${status.maskedHint || '****'}）`)
    } catch (failure) {
      setOpError(`保存 ASR 密钥失败：${messageOf(failure)}`)
    } finally {
      setAsrKeySaving(false)
    }
  }

  async function handleImportLocalAudio() {
    const trimmed = localAudioPath.trim()
    if (opDisabled || !trimmed || !projectId || validationError) return
    setBusyOp('import')
    setOpError('')
    try {
      const savedOK = await flushDraft()
      if (!savedOK) {
        setOpError('音频对齐参数尚未保存，请先修正参数。')
        return
      }
      const receipt = await mediaAPI.importLocalAudio({
        projectId,
        nodeId: id,
        sourcePath: trimmed,
        subtitlePath: localSubtitlePath.trim() || undefined,
      })
      if (scopeRef.current !== `${projectId}:${id}`) return
      if (onSyncGraphReceipt) await onSyncGraphReceipt(receipt, '导入音频')
      setLocalAudioPath('')
      setLocalSubtitlePath('')
    } catch (failure) {
      if (scopeRef.current === `${projectId}:${id}`) {
        setOpError(`导入失败：${messageOf(failure)}`)
      }
    } finally {
      if (scopeRef.current === `${projectId}:${id}`) setBusyOp(null)
    }
  }

  async function handleRealignCurrentVersion() {
    if (opDisabled || !projectId || !previewVersion || validationError) return
    setBusyOp('realign')
    setOpError('')
    try {
      const savedOK = await flushDraft()
      if (!savedOK) {
        setOpError('对齐参数尚未保存，请先修正参数。')
        return
      }
      const receipt = await mediaAPI.realignAudio({
        projectId,
        nodeId: id,
        sourceVersion: previewVersion.n,
      })
      if (scopeRef.current !== `${projectId}:${id}`) return
      if (onSyncGraphReceipt) await onSyncGraphReceipt(receipt, '重新对齐音频')
    } catch (failure) {
      if (scopeRef.current === `${projectId}:${id}`) {
        setOpError(`重新对齐失败：${messageOf(failure)}`)
      }
    } finally {
      if (scopeRef.current === `${projectId}:${id}`) setBusyOp(null)
    }
  }

  function seekToMs(targetMs: number) {
    const clamped = Math.max(0, targetMs)
    setCurrentTimeMs(clamped)
    if (audioRef.current) {
      audioRef.current.currentTime = clamped / 1000
    }
  }

  function handleTimelineTrackClick(event: ReactMouseEvent<HTMLDivElement>) {
    const totalMs = previewTiming?.durationMs || previewBundle?.durationMs || 0
    if (totalMs <= 0) return
    const rect = event.currentTarget.getBoundingClientRect()
    if (rect.width <= 0) return
    const ratio = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width))
    seekToMs(Math.round(ratio * totalMs))
  }

  const totalDurationMs = previewTiming?.durationMs || previewBundle?.durationMs || 0
  const segments = previewTiming?.segments ?? []
  const beats = previewTiming?.beats ?? []

  return (
    <>
      <NodeResizeHandles nodeId={id} visible={selected && !node.collapsed} disabled={mutationsDisabled} />
      <article className={`canvas-node audio-node${pathHighlighted ? ' is-path' : ''}${runningLocked ? ' is-running-locked' : ''}${node.locked ? ' is-content-locked' : ''}${node.stale ? ' is-stale' : ''}${node.collapsed ? ' is-collapsed' : ''}`}>
        <Handle
          id="audio-input"
          type="target"
          position={Position.Left}
          isConnectable={!runningLocked}
          isConnectableStart={false}
          isConnectableEnd={!runningLocked}
          aria-label={`连接到 ${node.title}`}
          className="node-input-handle"
        />
        <header className="canvas-node-head" tabIndex={-1}>
          <span className="canvas-node-kind audio-kind">配音</span>
          <strong title={node.title}>{node.title}</strong>
          <span className="canvas-node-status" role="status">{statusText}</span>
          {!node.collapsed ? <NodeSizeControl node={node} disabled={mutationsDisabled} onApply={data.onSetNodeLayout} /> : null}
          <NodeCollapseControl node={node} disabled={mutationsDisabled} onToggle={data.onSetNodeCollapsed} />
        </header>

        <div id={`node-content-${node.id}`} className="canvas-node-content audio-node-content nowheel" hidden={Boolean(node.collapsed)}>
          {versions.length > 1 ? (
            <div className="multimodal-version-bar" role="group" aria-label="音频版本预览切换">
              {versions.map((ver) => (
                <button
                  key={ver.n}
                  type="button"
                  className={`multimodal-version-pill nodrag${previewVersion?.n === ver.n ? ' is-active' : ''}`}
                  aria-pressed={previewVersion?.n === ver.n}
                  onClick={() => setSelectedVersionNum(ver.n)}
                >
                  v{ver.n}
                </button>
              ))}
            </div>
          ) : null}

          <div className="audio-mode-switch nodrag" role="group" aria-label="音频来源模式">
            <button
              type="button"
              className={`audio-mode-btn${draft.mode === AudioSourceMode.AudioSourceTTS ? ' is-active' : ''}`}
              aria-pressed={draft.mode === AudioSourceMode.AudioSourceTTS}
              disabled={fieldsDisabled}
              onClick={() => updateDraft((prev) => ({
                ...prev,
                mode: AudioSourceMode.AudioSourceTTS,
                alignMode: prev.alignMode === AudioAlignMode.AudioAlignSRTOnly ? AudioAlignMode.AudioAlignAuto : prev.alignMode,
              }))}
            >
              TTS 配音
            </button>
            <button
              type="button"
              className={`audio-mode-btn${draft.mode === AudioSourceMode.AudioSourceLocalImport ? ' is-active' : ''}`}
              aria-pressed={draft.mode === AudioSourceMode.AudioSourceLocalImport}
              disabled={fieldsDisabled}
              onClick={() => updateDraft((prev) => ({ ...prev, mode: AudioSourceMode.AudioSourceLocalImport }))}
            >
              本地导入
            </button>
            <span className="audio-save-indicator" role="status">
              {saveState === 'saving' ? '保存中…' : saveState === 'dirty' ? '待保存' : saveState === 'sync' ? '待同步' : saveState === 'error' ? '保存失败' : '已保存'}
            </span>
          </div>

          {incomingSlotEdges.length > 0 ? (
            <div className="audio-upstream-bar">
              <span className="multimodal-field-label">上游文本输入</span>
              <div className="audio-upstream-chips">
                {incomingSlotEdges.map((edge) => (
                  <span key={edge.edgeId} className="audio-upstream-chip">
                    {edge.sourceTitle}{isVersionedSourceType(edge.sourceType) ? (edge.sourceVersion > 0 ? ` v${edge.sourceVersion}` : ' 未绑定') : ''}
                  </span>
                ))}
              </div>
              {unboundVersionEdges.length > 0 ? (
                <p className="canvas-node-hint multimodal-unbound-hint">
                  存在未绑定版本的上游连线，请点击连线固定版本后再合成。
                </p>
              ) : null}
            </div>
          ) : null}

          {draft.mode === AudioSourceMode.AudioSourceTTS ? (
            <div className="multimodal-section nodrag">
              <div className="audio-param-grid">
                <label className="audio-field">
                  <span>语音引擎</span>
                  <select
                    aria-label="语音引擎"
                    className="multimodal-select"
                    value={draft.provider}
                    disabled={fieldsDisabled}
                    onChange={(event) => {
                      const nextProvider = event.currentTarget.value === 'openai_tts' ? 'openai_tts' : 'edge_tts'
                      updateDraft((prev) => ({
                        ...prev,
                        provider: nextProvider,
                        model: nextProvider === 'openai_tts' ? 'tts-1' : 'edge-neural',
                        voice: nextProvider === 'openai_tts' ? 'alloy' : 'zh-CN-XiaoxiaoNeural',
                        format: AudioOutputFormat.AudioFormatMP3,
                        pitchHz: nextProvider === 'openai_tts' ? '0' : prev.pitchHz,
                        volumePct: nextProvider === 'openai_tts' ? '0' : prev.volumePct,
                      }))
                    }}
                  >
                    <option value="edge_tts">Edge Neural（免费零密钥）</option>
                    <option value="openai_tts">OpenAI 兼容云端 TTS</option>
                  </select>
                </label>

                {draft.provider === 'edge_tts' ? (
                  <label className="audio-field">
                    <span>音色</span>
                    <select
                      aria-label="Edge 音色"
                      className="multimodal-select"
                      value={isCustomEdgeVoice ? CUSTOM_VOICE_SELECT_VALUE : draft.voice}
                      disabled={fieldsDisabled}
                      onChange={(event) => {
                        const val = event.currentTarget.value
                        if (val !== CUSTOM_VOICE_SELECT_VALUE) {
                          updateDraft((prev) => ({ ...prev, voice: val }))
                        }
                      }}
                    >
                      {voices.map((v) => (
                        <option key={v.id} value={v.id}>{v.displayName}</option>
                      ))}
                      {isCustomEdgeVoice ? <option value={CUSTOM_VOICE_SELECT_VALUE}>自定义 Neural 音色</option> : null}
                    </select>
                  </label>
                ) : (
                  <label className="audio-field">
                    <span>云端音色</span>
                    <select
                      aria-label="云端音色"
                      className="multimodal-select"
                      value={draft.voice}
                      disabled={fieldsDisabled}
                      onChange={(event) => updateDraft((prev) => ({ ...prev, voice: event.currentTarget.value }))}
                    >
                      {OPENAI_VOICES.map((v) => (
                        <option key={v} value={v}>{v}</option>
                      ))}
                    </select>
                  </label>
                )}
              </div>

              {draft.provider === 'openai_tts' ? (
                <div className="audio-param-grid">
                  <label className="audio-field">
                    <span>模型</span>
                    <input
                      type="text"
                      aria-label="TTS 模型"
                      className="multimodal-input"
                      value={draft.model}
                      disabled={fieldsDisabled}
                      placeholder="tts-1"
                      onChange={(event) => updateDraft((prev) => ({ ...prev, model: event.currentTarget.value }))}
                    />
                  </label>
                  <label className="audio-field">
                    <span>输出格式</span>
                    <select
                      aria-label="音频格式"
                      className="multimodal-select"
                      value={draft.format}
                      disabled={fieldsDisabled}
                      onChange={(event) => updateDraft((prev) => ({ ...prev, format: event.currentTarget.value as AudioOutputFormat }))}
                    >
                      <option value={AudioOutputFormat.AudioFormatMP3}>MP3</option>
                      <option value={AudioOutputFormat.AudioFormatWAV}>WAV</option>
                      <option value={AudioOutputFormat.AudioFormatFLAC}>FLAC</option>
                      <option value={AudioOutputFormat.AudioFormatAAC}>AAC</option>
                    </select>
                  </label>
                </div>
              ) : null}

              {draft.provider === 'openai_tts' ? (
                <label className="audio-field">
                  <span>自定义 HTTPS BaseURL（可选）</span>
                  <input
                    type="text"
                    aria-label="TTS BaseURL"
                    className="multimodal-input"
                    value={draft.baseUrl}
                    disabled={fieldsDisabled}
                    placeholder="https://api.openai.com/v1"
                    onChange={(event) => updateDraft((prev) => ({ ...prev, baseUrl: event.currentTarget.value }))}
                  />
                </label>
              ) : null}

              <div className="audio-param-grid-3">
                <label className="audio-field">
                  <span>语速</span>
                  <input
                    type="number"
                    aria-label="语速"
                    className="multimodal-input"
                    min={0.5}
                    max={2.0}
                    step={0.1}
                    value={draft.speed}
                    disabled={fieldsDisabled}
                    onChange={(event) => updateDraft((prev) => ({ ...prev, speed: event.currentTarget.value }))}
                  />
                </label>
                <label className="audio-field">
                  <span>音调(Hz)</span>
                  <input
                    type="number"
                    aria-label="音调"
                    className="multimodal-input"
                    min={-50}
                    max={50}
                    step={1}
                    value={draft.pitchHz}
                    disabled={fieldsDisabled || draft.provider !== 'edge_tts'}
                    onChange={(event) => updateDraft((prev) => ({ ...prev, pitchHz: event.currentTarget.value }))}
                  />
                </label>
                <label className="audio-field">
                  <span>音量(%)</span>
                  <input
                    type="number"
                    aria-label="音量"
                    className="multimodal-input"
                    min={-50}
                    max={50}
                    step={5}
                    value={draft.volumePct}
                    disabled={fieldsDisabled || draft.provider !== 'edge_tts'}
                    onChange={(event) => updateDraft((prev) => ({ ...prev, volumePct: event.currentTarget.value }))}
                  />
                </label>
              </div>

              <label className="audio-field">
                <span>旁白文本（可选，与上游脚本/提示词合并）</span>
                <textarea
                  aria-label="旁白文本"
                  className="multimodal-textarea"
                  rows={3}
                  value={draft.instruction}
                  disabled={fieldsDisabled}
                  placeholder="输入配音旁白，或连接上游提示词/脚本节点…"
                  onChange={(event) => updateDraft((prev) => ({ ...prev, instruction: event.currentTarget.value }))}
                />
              </label>

              <div className="audio-param-grid">
                <label className="audio-field">
                  <span>对齐策略</span>
                  <select
                    aria-label="时间戳对齐策略"
                    className="multimodal-select"
                    value={draft.alignMode === AudioAlignMode.AudioAlignSRTOnly ? AudioAlignMode.AudioAlignAuto : draft.alignMode}
                    disabled={fieldsDisabled}
                    onChange={(event) => updateDraft((prev) => ({ ...prev, alignMode: event.currentTarget.value as AudioAlignMode }))}
                  >
                    <option value={AudioAlignMode.AudioAlignAuto}>自动（本地 Whisper → 静音切分）</option>
                    <option value={AudioAlignMode.AudioAlignWhisperCLI}>本地 Whisper CLI</option>
                    <option value={AudioAlignMode.AudioAlignCloudASR}>云端 Whisper ASR</option>
                    <option value={AudioAlignMode.AudioAlignNone}>不对齐（仅时长）</option>
                  </select>
                </label>
                <label className="audio-field">
                  <span>语言（可选）</span>
                  <input
                    type="text"
                    aria-label="语言标签"
                    className="multimodal-input"
                    value={draft.language}
                    disabled={fieldsDisabled}
                    placeholder="zh-CN / en-US"
                    onChange={(event) => updateDraft((prev) => ({ ...prev, language: event.currentTarget.value }))}
                  />
                </label>
              </div>

              {draft.alignMode === AudioAlignMode.AudioAlignCloudASR ? (
                <div className="audio-asr-extra">
                  <div className="audio-param-grid">
                    <label className="audio-field">
                      <span>ASR 模型</span>
                      <input
                        type="text"
                        aria-label="ASR 模型"
                        className="multimodal-input"
                        value={draft.asrModel}
                        disabled={fieldsDisabled}
                        placeholder="whisper-1"
                        onChange={(event) => updateDraft((prev) => ({ ...prev, asrModel: event.currentTarget.value }))}
                      />
                    </label>
                    <label className="audio-field">
                      <span>ASR BaseURL</span>
                      <input
                        type="text"
                        aria-label="ASR BaseURL"
                        className="multimodal-input"
                        value={draft.asrBaseUrl}
                        disabled={fieldsDisabled}
                        placeholder="https://api.openai.com/v1"
                        onChange={(event) => updateDraft((prev) => ({ ...prev, asrBaseUrl: event.currentTarget.value }))}
                      />
                    </label>
                  </div>
                  <div className="multimodal-inline-row">
                    <input
                      type="password"
                      aria-label="快速保存 OpenAI ASR API Key"
                      className="multimodal-input"
                      value={asrKeyInput}
                      disabled={asrKeySaving}
                      placeholder="可选：在此保存 openai_asr API Key"
                      onChange={(event) => setAsrKeyInput(event.currentTarget.value)}
                    />
                    <button
                      type="button"
                      className="multimodal-mini-btn"
                      disabled={asrKeySaving || !asrKeyInput.trim()}
                      onClick={() => void handleInlineSaveASRKey()}
                    >
                      {asrKeySaving ? '保存中…' : '保存 ASR 密钥'}
                    </button>
                  </div>
                  {asrKeyNotice ? <p className="canvas-node-hint" role="status">{asrKeyNotice}</p> : null}
                </div>
              ) : null}

              <label className="multimodal-check">
                <input
                  type="checkbox"
                  checked={draft.extractBeat}
                  disabled={fieldsDisabled}
                  onChange={(event) => updateDraft((prev) => ({ ...prev, extractBeat: event.currentTarget.checked }))}
                />
                <span>提取音乐节拍锚点 (Beats)</span>
              </label>

              <button
                ref={previewTriggerRef}
                type="button"
                className="multimodal-action-btn"
                disabled={opDisabled || Boolean(validationError)}
                onClick={() => void handleOpenSynthesisPreview()}
              >
                {busyOp === 'preview' ? '正在预检…' : busyOp === 'synthesize' ? '正在合成配音…' : '预览并生成配音'}
              </button>
            </div>
          ) : (
            <div className="multimodal-section nodrag">
              <label className="audio-field">
                <span>本地音频文件</span>
                <div className="multimodal-inline-row">
                  <input
                    type="text"
                    aria-label="本地音频路径"
                    className="multimodal-input"
                    value={localAudioPath}
                    disabled={opDisabled}
                    placeholder="输入 MP3/WAV/FLAC/M4A 路径"
                    onChange={(event) => setLocalAudioPath(event.currentTarget.value)}
                  />
                  {mediaAPI.pickLocalAudioFile ? (
                    <button type="button" className="multimodal-mini-btn" disabled={opDisabled} onClick={() => void handleBrowseAudio()}>
                      浏览…
                    </button>
                  ) : null}
                </div>
              </label>

              <label className="audio-field">
                <span>伴随 SRT 字幕（可选）</span>
                <div className="multimodal-inline-row">
                  <input
                    type="text"
                    aria-label="本地 SRT 字幕路径"
                    className="multimodal-input"
                    value={localSubtitlePath}
                    disabled={opDisabled}
                    placeholder="留空则按对齐策略自动生成"
                    onChange={(event) => setLocalSubtitlePath(event.currentTarget.value)}
                  />
                  {mediaAPI.pickLocalSubtitleFile ? (
                    <button type="button" className="multimodal-mini-btn" disabled={opDisabled} onClick={() => void handleBrowseSubtitle()}>
                      浏览…
                    </button>
                  ) : null}
                </div>
              </label>

              <div className="audio-param-grid">
                <label className="audio-field">
                  <span>对齐策略</span>
                  <select
                    aria-label="时间戳对齐策略"
                    className="multimodal-select"
                    value={draft.alignMode}
                    disabled={fieldsDisabled}
                    onChange={(event) => updateDraft((prev) => ({ ...prev, alignMode: event.currentTarget.value as AudioAlignMode }))}
                  >
                    <option value={AudioAlignMode.AudioAlignAuto}>自动（本地 Whisper → 静音切分）</option>
                    <option value={AudioAlignMode.AudioAlignWhisperCLI}>本地 Whisper CLI</option>
                    <option value={AudioAlignMode.AudioAlignCloudASR}>云端 Whisper ASR</option>
                    <option value={AudioAlignMode.AudioAlignSRTOnly}>仅使用导入 SRT</option>
                    <option value={AudioAlignMode.AudioAlignNone}>不对齐（仅时长）</option>
                  </select>
                </label>
                <label className="audio-field">
                  <span>语言（可选）</span>
                  <input
                    type="text"
                    aria-label="语言标签"
                    className="multimodal-input"
                    value={draft.language}
                    disabled={fieldsDisabled}
                    placeholder="zh-CN / en-US"
                    onChange={(event) => updateDraft((prev) => ({ ...prev, language: event.currentTarget.value }))}
                  />
                </label>
              </div>

              {draft.alignMode === AudioAlignMode.AudioAlignCloudASR ? (
                <div className="audio-asr-extra">
                  <div className="audio-param-grid">
                    <label className="audio-field">
                      <span>ASR 模型</span>
                      <input
                        type="text"
                        aria-label="ASR 模型"
                        className="multimodal-input"
                        value={draft.asrModel}
                        disabled={fieldsDisabled}
                        placeholder="whisper-1"
                        onChange={(event) => updateDraft((prev) => ({ ...prev, asrModel: event.currentTarget.value }))}
                      />
                    </label>
                    <label className="audio-field">
                      <span>ASR BaseURL</span>
                      <input
                        type="text"
                        aria-label="ASR BaseURL"
                        className="multimodal-input"
                        value={draft.asrBaseUrl}
                        disabled={fieldsDisabled}
                        placeholder="https://api.openai.com/v1"
                        onChange={(event) => updateDraft((prev) => ({ ...prev, asrBaseUrl: event.currentTarget.value }))}
                      />
                    </label>
                  </div>
                  <div className="multimodal-inline-row">
                    <input
                      type="password"
                      aria-label="快速保存 OpenAI ASR API Key"
                      className="multimodal-input"
                      value={asrKeyInput}
                      disabled={asrKeySaving}
                      placeholder="可选：在此保存 openai_asr API Key"
                      onChange={(event) => setAsrKeyInput(event.currentTarget.value)}
                    />
                    <button
                      type="button"
                      className="multimodal-mini-btn"
                      disabled={asrKeySaving || !asrKeyInput.trim()}
                      onClick={() => void handleInlineSaveASRKey()}
                    >
                      {asrKeySaving ? '保存中…' : '保存 ASR 密钥'}
                    </button>
                  </div>
                  {asrKeyNotice ? <p className="canvas-node-hint" role="status">{asrKeyNotice}</p> : null}
                </div>
              ) : null}

              <label className="multimodal-check">
                <input
                  type="checkbox"
                  checked={draft.extractBeat}
                  disabled={fieldsDisabled}
                  onChange={(event) => updateDraft((prev) => ({ ...prev, extractBeat: event.currentTarget.checked }))}
                />
                <span>提取音乐节拍锚点 (Beats)</span>
              </label>

              <button
                type="button"
                className="multimodal-action-btn"
                disabled={opDisabled || !localAudioPath.trim() || Boolean(validationError)}
                onClick={() => void handleImportLocalAudio()}
              >
                {busyOp === 'import' ? '正在导入对齐…' : '导入并对齐音频'}
              </button>
            </div>
          )}

          {validationError ? <p className="multimodal-inline-error" role="alert">{validationError}</p> : null}
          {saveError ? <p className="multimodal-inline-error" role="alert">{saveError}</p> : null}
          {opError ? <p className="multimodal-inline-error" role="alert">{opError}</p> : null}

          {previewVersion ? (
            <div className="audio-result-box nodrag">
              {previewRead?.status === 'loading' ? (
                <p className="canvas-node-hint" role="status">正在读取音频与时间轴 v{previewVersion.n}…</p>
              ) : null}
              {previewRead?.status === 'error' ? (
                <div className="multimodal-inline-error" role="alert">
                  <span>读取失败：{previewRead.error}</span>
                  <button type="button" className="multimodal-mini-btn" onClick={() => loadVersion(previewVersion, true)}>重试</button>
                </div>
              ) : null}
              {previewRead?.status === 'ready' && !previewBundle ? (
                <div className="multimodal-inline-error" role="alert">
                  <span>音频清单格式无效，无法预览。</span>
                </div>
              ) : null}
              {previewBundle ? (
                <>
                  {mediaLoadError ? (
                    <div className="multimodal-inline-error" role="alert">
                      <span>{mediaLoadError}</span>
                      <button
                        type="button"
                        className="multimodal-mini-btn"
                        onClick={() => {
                          setMediaLoadError('')
                          setMediaReloadNonce((n) => n + 1)
                        }}
                      >
                        重试
                      </button>
                    </div>
                  ) : (
                    <audio
                      ref={audioRef}
                      key={`${id}:${previewVersion.n}:${previewVersion.artifactId}:${mediaReloadNonce}`}
                      className="audio-node-player"
                      controls
                      preload="metadata"
                      aria-label={`${node.title} v${previewVersion.n} 音频试听`}
                      src={buildNodeMediaUrl(projectId, id, previewVersion.n, previewVersion.artifactId, 'primary')}
                      onTimeUpdate={(event) => setCurrentTimeMs(Math.round(event.currentTarget.currentTime * 1000))}
                      onSeeked={(event) => setCurrentTimeMs(Math.round(event.currentTarget.currentTime * 1000))}
                      onError={() => setMediaLoadError('本地音频流加载失败，请检查 CAS 完整性。')}
                    />
                  )}

                  {totalDurationMs > 0 ? (
                    <div
                      className="audio-wave-track"
                      role="group"
                      aria-label="语音区间与节拍轨道"
                      onClick={handleTimelineTrackClick}
                    >
                      {segments.map((seg) => {
                        const leftPct = (seg.startMs / totalDurationMs) * 100
                        const widthPct = Math.max(1.5, ((seg.endMs - seg.startMs) / totalDurationMs) * 100)
                        const active = currentTimeMs >= seg.startMs && currentTimeMs < seg.endMs
                        return (
                          <span
                            key={seg.index}
                            className={`audio-wave-seg${active ? ' is-active' : ''}`}
                            style={{ left: `${leftPct}%`, width: `${widthPct}%` }}
                          />
                        )
                      })}
                      {beats.map((beat, idx) => (
                        <span
                          key={`${beat.atMs}-${idx}`}
                          className="audio-beat-tick"
                          style={{
                            left: `${(beat.atMs / totalDurationMs) * 100}%`,
                            height: `${Math.max(25, Math.round((beat.strength ?? 0.5) * 80))}%`,
                          }}
                        />
                      ))}
                      <span
                        className="audio-playhead"
                        style={{ left: `${Math.min(100, (currentTimeMs / totalDurationMs) * 100)}%` }}
                      />
                    </div>
                  ) : null}

                  <div className="multimodal-meta-row">
                    <span>{formatMs(previewBundle.durationMs)}</span>
                    <span>{previewBundle.format.toUpperCase()} · {formatBytes(previewBundle.sizeBytes)}</span>
                    {previewTiming ? (
                      <span>{alignSourceLabel(previewTiming.alignSource)} · {granularityLabel(previewTiming.granularity)}</span>
                    ) : null}
                    {beats.length > 0 ? <span>节拍 ×{beats.length}</span> : null}
                    <a
                      className="audio-srt-link"
                      href={buildNodeMediaUrl(projectId, id, previewVersion.n, previewVersion.artifactId, 'srt')}
                      download={`${node.id}-v${previewVersion.n}.srt`}
                    >
                      SRT
                    </a>
                  </div>

                  {segments.length > 0 ? (
                    <div className="audio-timeline-list" role="list" aria-label="字幕时间轴">
                      {segments.map((seg) => {
                        const segActive = currentTimeMs >= seg.startMs && currentTimeMs < seg.endMs
                        return (
                          <div key={seg.index} role="listitem">
                            <button
                              type="button"
                              className={`audio-timeline-cue${segActive ? ' is-active' : ''}`}
                              onClick={() => seekToMs(seg.startMs)}
                            >
                              <span className="audio-cue-time">{formatMs(seg.startMs)} – {formatMs(seg.endMs)}</span>
                              <span className="audio-cue-text">{seg.text}</span>
                              {seg.words && seg.words.length > 0 ? (
                                <span className="audio-word-chips">
                                  {seg.words.map((word, wIdx) => {
                                    const wordActive = currentTimeMs >= word.startMs && currentTimeMs < word.endMs
                                    return (
                                      <span
                                        key={`${seg.index}-${wIdx}-${word.startMs}`}
                                        className={`audio-word-chip${wordActive ? ' is-active' : ''}`}
                                      >
                                        {word.text}
                                      </span>
                                    )
                                  })}
                                </span>
                              ) : null}
                            </button>
                          </div>
                        )
                      })}
                    </div>
                  ) : (
                    <p className="canvas-node-hint">当前版本仅包含精确时长（无分段字幕），可切换对齐策略后重新对齐。</p>
                  )}

                  <div className="audio-realign-row">
                    <button
                      type="button"
                      className="multimodal-mini-btn"
                      disabled={opDisabled || Boolean(validationError)}
                      onClick={() => void handleRealignCurrentVersion()}
                    >
                      {busyOp === 'realign' ? '重新对齐中…' : `重新对齐 v${previewVersion.n} → 新版本`}
                    </button>
                  </div>
                </>
              ) : null}
            </div>
          ) : (
            <p className="canvas-node-hint">配置配音参数或导入本地音频，生成 audio_bundle@1、timing@1 与 SRT 字幕。</p>
          )}
        </div>

        <Handle
          id="audio-output"
          type="source"
          position={Position.Right}
          isConnectable={!runningLocked}
          isConnectableStart={!runningLocked}
          isConnectableEnd={false}
          aria-label={`${node.title} 输出端口`}
          className="node-output-handle"
        />
      </article>

      {previewDialog ? createPortal(
        <div
          className="video-gen-confirm-backdrop"
          onClick={(event) => { if (event.target === event.currentTarget) closePreviewDialog() }}
        >
          <div
            className="video-gen-confirm-dialog"
            role="dialog"
            aria-modal="true"
            aria-label="确认合成配音参数"
            onKeyDown={handleDialogKeyDown}
          >
            <div className="video-gen-confirm-head">
              <h2>确认合成配音参数</h2>
              <span>{previewDialog.provider === 'openai_tts' ? 'OpenAI 兼容云端 TTS' : 'Edge Neural TTS'}</span>
            </div>
            <dl className="video-gen-confirm-summary">
              <div><dt>引擎 / 模型</dt><dd>{previewDialog.provider} · {previewDialog.model}</dd></div>
              <div><dt>音色 / 格式</dt><dd>{previewDialog.voice} · {String(previewDialog.format).toUpperCase()}</dd></div>
              <div><dt>语速 / 语言</dt><dd>{previewDialog.speed}x · {previewDialog.language || '自动'}</dd></div>
              <div><dt>字数</dt><dd>{previewDialog.runeCount} 字符</dd></div>
            </dl>
            <div className="video-gen-confirm-prompt">{previewDialog.text}</div>
            {previewDialog.slots && previewDialog.slots.length > 0 ? (
              <div className="video-gen-confirm-slots">
                <strong>上游来源</strong>
                <ul>
                  {previewDialog.slots.map((slot) => (
                    <li key={slot.edgeId}>
                      <span>{slot.sourceNodeId}</span>
                      <small>{slot.summary}</small>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}
            {previewDialog.requiresCredential && !previewDialog.credentialConfigured ? (
              <div className="video-gen-confirm-secret">
                <strong>尚未配置 OpenAI TTS 凭据</strong>
                <div className="multimodal-inline-row">
                  <input
                    type="password"
                    aria-label="弹窗内输入 OpenAI TTS API Key"
                    className="multimodal-input"
                    value={inlineKeyInput}
                    disabled={inlineKeySaving}
                    placeholder="输入 OpenAI 兼容 TTS API Key（DPAPI 加密保存）"
                    onChange={(event) => setInlineKeyInput(event.currentTarget.value)}
                  />
                  <button
                    type="button"
                    className="multimodal-mini-btn"
                    disabled={inlineKeySaving || !inlineKeyInput.trim()}
                    onClick={() => void handleInlineSaveTTSKey()}
                  >
                    {inlineKeySaving ? '保存中…' : '保存密钥'}
                  </button>
                </div>
                {inlineKeyError ? <p className="multimodal-inline-error" role="alert">{inlineKeyError}</p> : null}
              </div>
            ) : null}
            <div className="video-gen-confirm-actions">
              <button ref={dialogCancelRef} type="button" className="multimodal-mini-btn" onClick={closePreviewDialog}>
                取消
              </button>
              <button
                type="button"
                className="multimodal-action-btn"
                disabled={busyOp !== null || (previewDialog.requiresCredential && !previewDialog.credentialConfigured)}
                onClick={() => void handleConfirmSynthesize()}
              >
                {busyOp === 'synthesize' ? '正在合成…' : '确认合成配音'}
              </button>
            </div>
          </div>
        </div>,
        document.body,
      ) : null}
    </>
  )
})
