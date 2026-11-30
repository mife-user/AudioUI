import { memo, useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { Handle, Position, type NodeProps } from '@xyflow/react'
import type {
  AssetVersion,
  AssetVersionDetail,
  Node,
  NodeParams,
  VideoGenPreview,
} from '../../bindings/audio-ui/internal/domain/entity'
import {
  EdgeRole,
  FrameExtractMode,
  FrameImageFormat,
  MediaTaskStatus,
  VideoAspectRatio,
  VideoResolution,
  type SeedanceModelSpec,
} from '../../bindings/audio-ui/internal/domain/valueobject'
import {
  buildNodeMediaUrl,
  FALLBACK_SEEDANCE_MODELS,
  mediaGenAPI as defaultMediaGenAPI,
} from '../api/mediagen'
import {
  isMediaTaskActiveStatus,
  selectLatestTaskForNode,
  useMediaTaskStore,
} from '../stores/mediaTaskStore'
import { edgeRoleLabel, isMultimodalNodeType, nodeHandleLayoutKey, type CanvasFlowNode } from './flowModel'
import { NodeCollapseControl, NodeResizeHandles, NodeSizeControl } from './NodeLayoutControls'
import { useMeasuredNodeHandles } from './useMeasuredNodeHandles'

const PARAM_SAVE_DEBOUNCE_MS = 320
const CUSTOM_EP_SELECT_VALUE = '__custom_ep__'

const TARGET_SLOT_HANDLES = [
  { id: 'video_gen-input', role: EdgeRole.EdgeRoleDefault, label: '通用', className: 'video-gen-handle-default' },
  { id: 'video_gen-slot-prompt', role: EdgeRole.EdgeRolePrompt, label: '提示词', className: 'video-gen-handle-prompt' },
  { id: 'video_gen-slot-first_frame', role: EdgeRole.EdgeRoleFirstFrame, label: '首帧', className: 'video-gen-handle-first_frame' },
  { id: 'video_gen-slot-last_frame', role: EdgeRole.EdgeRoleLastFrame, label: '尾帧', className: 'video-gen-handle-last_frame' },
  { id: 'video_gen-slot-reference_image', role: EdgeRole.EdgeRoleReferenceImage, label: '参考图', className: 'video-gen-handle-reference_image' },
] as const

type VideoGenDraft = {
  model: string
  resolution: VideoResolution
  aspectRatio: VideoAspectRatio
  durationSec: string
  seed: string
  generateAudio: boolean
  watermark: boolean
  instruction: string
}

type VideoAssetManifestPayload = {
  mediaArtifactId: string
  model: string
  resolution: string
  aspectRatio: string
  requestedDurationSec: number
  stream?: {
    durationMs?: number
    video?: {
      width?: number
      height?: number
      fps?: number
      codec?: string
    }
    audio?: {
      codec?: string
    }
  }
  firstFrameThumbArtifactId?: string
  lastFrameThumbArtifactId?: string
}

type AssetReadState = {
  status: 'loading' | 'ready' | 'error'
  detail?: AssetVersionDetail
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

function taskStatusLabel(status: MediaTaskStatus | string | undefined): string {
  switch (status) {
    case MediaTaskStatus.MediaTaskSubmitting: return '正在提交任务'
    case MediaTaskStatus.MediaTaskQueued: return '远端排队中'
    case MediaTaskStatus.MediaTaskRunning: return '视频生成中'
    case MediaTaskStatus.MediaTaskDownloading: return '正在下载固化到本地 CAS'
    case MediaTaskStatus.MediaTaskVerifying: return '正在校验音视频流'
    case MediaTaskStatus.MediaTaskSucceeded: return '生成完成'
    case MediaTaskStatus.MediaTaskFailed: return '生成失败'
    case MediaTaskStatus.MediaTaskCanceled: return '已取消'
    default: return ''
  }
}

function parseVideoManifest(payload: string): VideoAssetManifestPayload | null {
  try {
    const raw: unknown = JSON.parse(payload)
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null
    const obj = raw as Record<string, unknown>
    if (typeof obj.mediaArtifactId !== 'string') return null
    return {
      mediaArtifactId: obj.mediaArtifactId,
      model: typeof obj.model === 'string' ? obj.model : '',
      resolution: typeof obj.resolution === 'string' ? obj.resolution : '',
      aspectRatio: typeof obj.aspectRatio === 'string' ? obj.aspectRatio : '',
      requestedDurationSec: typeof obj.requestedDurationSec === 'number' ? obj.requestedDurationSec : 0,
      stream: obj.stream && typeof obj.stream === 'object' ? (obj.stream as VideoAssetManifestPayload['stream']) : undefined,
      firstFrameThumbArtifactId: typeof obj.firstFrameThumbArtifactId === 'string' ? obj.firstFrameThumbArtifactId : undefined,
      lastFrameThumbArtifactId: typeof obj.lastFrameThumbArtifactId === 'string' ? obj.lastFrameThumbArtifactId : undefined,
    }
  } catch {
    return null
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

function resolveModelSpec(modelId: string, models: SeedanceModelSpec[]): SeedanceModelSpec {
  const catalog = models.length ? models : FALLBACK_SEEDANCE_MODELS
  const trimmed = modelId.trim()
  const found = catalog.find((item) => item.id === trimmed)
  if (found) return found
  if (trimmed.startsWith('ep-')) {
    const base = catalog.find((item) => item.id === 'doubao-seedance-2-5-260628') ?? FALLBACK_SEEDANCE_MODELS[2]
    return {
      ...base,
      id: trimmed,
      displayName: `Ark 接入点 (${trimmed})`,
      isEndpoint: true,
    }
  }
  return catalog[0] ?? FALLBACK_SEEDANCE_MODELS[0]
}

function draftFromNode(node: Node, hasFrameConstraint: boolean, hasAnyImageSlot: boolean): VideoGenDraft {
  const vg = node.params?.videoGen
  const model = vg?.model?.trim() || FALLBACK_SEEDANCE_MODELS[0].id
  const resolution = vg?.resolution || VideoResolution.VideoResolution720p
  const aspectRatio = hasFrameConstraint
    ? VideoAspectRatio.VideoRatioAdaptive
    : !hasAnyImageSlot && vg?.aspectRatio === VideoAspectRatio.VideoRatioAdaptive
      ? VideoAspectRatio.VideoRatio16x9
      : (vg?.aspectRatio || VideoAspectRatio.VideoRatio16x9)
  const durationSec = vg?.durationSec ? String(vg.durationSec) : '5'
  return {
    model,
    resolution,
    aspectRatio,
    durationSec,
    seed: vg?.seed !== undefined && vg?.seed !== null ? String(vg.seed) : '',
    generateAudio: Boolean(vg?.generateAudio),
    watermark: Boolean(vg?.watermark),
    instruction: node.params?.instruction ?? '',
  }
}

function draftError(draft: VideoGenDraft, spec: SeedanceModelSpec, catalog: SeedanceModelSpec[]): string {
  const trimmedModel = draft.model.trim()
  if (!trimmedModel) return '请选择或输入 Seedance 模型。'
  if (!catalog.some((m) => m.id === trimmedModel) && !/^ep-[a-zA-Z0-9_-]{4,64}$/.test(trimmedModel)) {
    return '自定义接入点格式须为 ep-XXXX（至少 4 位字母/数字）。'
  }
  const dur = Number(draft.durationSec)
  if (!Number.isInteger(dur)) return '时长必须是整数秒。'
  if (dur === -1) {
    if (!spec.capabilities.supportsAutoDuration) return '所选模型不支持智能时长 (-1)。'
  } else if (dur < spec.capabilities.minDurationSec || dur > spec.capabilities.maxDurationSec) {
    return `时长须在 ${spec.capabilities.minDurationSec}～${spec.capabilities.maxDurationSec} 秒（或 -1 智能时长）。`
  }
  if (draft.seed.trim() !== '') {
    const seedVal = Number(draft.seed)
    if (!Number.isInteger(seedVal) || seedVal < -1 || seedVal > 4294967295) {
      return 'Seed 须为 -1 到 4294967295 的整数。'
    }
  }
  return ''
}

function paramsFromDraft(draft: VideoGenDraft, hasFrameConstraint: boolean, hasAnyImageSlot: boolean): NodeParams {
  const dur = Number(draft.durationSec)
  const seedTrimmed = draft.seed.trim()
  const resolvedRatio = hasFrameConstraint
    ? VideoAspectRatio.VideoRatioAdaptive
    : !hasAnyImageSlot && draft.aspectRatio === VideoAspectRatio.VideoRatioAdaptive
      ? VideoAspectRatio.VideoRatio16x9
      : draft.aspectRatio
  return {
    instruction: draft.instruction,
    videoGen: {
      provider: 'seedance',
      model: draft.model.trim(),
      resolution: draft.resolution,
      aspectRatio: resolvedRatio,
      durationSec: Number.isInteger(dur) ? dur : 5,
      seed: seedTrimmed !== '' ? Number(seedTrimmed) : undefined,
      generateAudio: draft.generateAudio,
      watermark: draft.watermark,
    },
  }
}

function needsConstraintParamSync(node: Node, hasFrameConstraint: boolean, hasAnyImageSlot: boolean): boolean {
  const savedRatio = node.params?.videoGen?.aspectRatio
  if (hasFrameConstraint && savedRatio && savedRatio !== VideoAspectRatio.VideoRatioAdaptive) {
    return true
  }
  if (!hasAnyImageSlot && savedRatio === VideoAspectRatio.VideoRatioAdaptive) {
    return true
  }
  return false
}

export const VideoGenNode = memo(function VideoGenNode({ id, data, selected }: NodeProps<CanvasFlowNode>) {
  const {
    node,
    projectId = '',
    runningLocked,
    pathHighlighted,
    mutationsDisabled,
    paramsEditingDisabled = mutationsDisabled,
    incomingSlotEdges = [],
    mediaGenAPI = defaultMediaGenAPI,
    onUpdateNodeParams,
    onGetNodeAssetVersion,
    onRegisterNodeDraftFlush,
    onFlushUpstreamPrompts,
    onSyncGraphReceipt,
    onLocateNode,
  } = data

  const requiredHandles = [
    ...TARGET_SLOT_HANDLES.map((item) => ({ id: item.id, type: 'target' as const })),
    { id: 'video_gen-output', type: 'source' as const },
  ]
  useMeasuredNodeHandles(id, nodeHandleLayoutKey('video_gen', data), projectId, requiredHandles, data.onNodeHandlesMeasured)

  const models = useMediaTaskStore((state) => state.models)
  const setModels = useMediaTaskStore((state) => state.setModels)
  const latestTask = useMediaTaskStore(useMemo(() => selectLatestTaskForNode(id, projectId), [id, projectId]))

  useEffect(() => {
    if (models.length > 0) return
    let active = true
    void mediaGenAPI.listVideoModels().then((list) => {
      if (active && list?.length) setModels(list)
    }).catch(() => undefined)
    return () => { active = false }
  }, [mediaGenAPI, models.length, setModels])

  const hasFirstFrame = incomingSlotEdges.some((edge) => edge.edgeRole === EdgeRole.EdgeRoleFirstFrame)
  const hasLastFrame = incomingSlotEdges.some((edge) => edge.edgeRole === EdgeRole.EdgeRoleLastFrame)
  const refImageCount = incomingSlotEdges.filter((edge) => edge.edgeRole === EdgeRole.EdgeRoleReferenceImage).length
  const hasFrameConstraint = hasFirstFrame || hasLastFrame
  const hasAnyImageSlot = hasFrameConstraint || refImageCount > 0

  const initialDraft = draftFromNode(node, hasFrameConstraint, hasAnyImageSlot)
  const [draft, setDraft] = useState<VideoGenDraft>(initialDraft)
  const [saveState, setSaveState] = useState<SaveState>('saved')
  const [saveError, setSaveError] = useState('')
  const latestDraft = useRef(initialDraft)
  const editVersion = useRef(0)
  const savedVersion = useRef(0)
  const saveQueue = useRef(Promise.resolve())
  const activeSave = useRef<{ version: number; promise: Promise<void> } | null>(null)
  const saveTimer = useRef<number | null>(null)
  const composing = useRef(false)
  const identity = useRef({ projectId, nodeId: node.id })
  const currentProjectId = useRef(projectId)
  const currentNodeId = useRef(node.id)
  const nodeRef = useRef(node)
  const hasFrameConstraintRef = useRef(hasFrameConstraint)
  const hasAnyImageSlotRef = useRef(hasAnyImageSlot)
  currentProjectId.current = projectId
  currentNodeId.current = node.id
  nodeRef.current = node
  hasFrameConstraintRef.current = hasFrameConstraint
  hasAnyImageSlotRef.current = hasAnyImageSlot
  const saveCallback = useRef(onUpdateNodeParams)
  saveCallback.current = onUpdateNodeParams
  const flushCallback = useRef<() => Promise<boolean>>(async () => true)

  const catalog = models.length ? models : FALLBACK_SEEDANCE_MODELS
  const activeSpec = resolveModelSpec(draft.model, catalog)
  const validationError = draftError(draft, activeSpec, catalog)

  const versions = node.assetVersions ?? []
  const latestVersion = versions[versions.length - 1]
  const [selectedVersionNum, setSelectedVersionNum] = useState<number | null>(latestVersion?.n ?? null)
  const prevVersionCount = useRef(versions.length)
  const [reads, setReads] = useState<Record<string, AssetReadState>>({})
  const readsRef = useRef(reads)
  readsRef.current = reads
  const inFlight = useRef(new Set<string>())

  const [previewBusy, setPreviewBusy] = useState(false)
  const [startBusy, setStartBusy] = useState(false)
  const [cancelBusy, setCancelBusy] = useState(false)
  const [chainBusy, setChainBusy] = useState(false)
  const [createNextVideoGen, setCreateNextVideoGen] = useState(true)
  const [opError, setOpError] = useState('')
  const [mediaLoadError, setMediaLoadError] = useState('')
  const [mediaReloadNonce, setMediaReloadNonce] = useState(0)
  const [confirmPreview, setConfirmPreview] = useState<VideoGenPreview | null>(null)
  const [inlineAPIKey, setInlineAPIKey] = useState('')
  const [keyBusy, setKeyBusy] = useState(false)
  const [keyError, setKeyError] = useState('')
  const previewTriggerRef = useRef<HTMLButtonElement>(null)
  const confirmDialogRef = useRef<HTMLElement>(null)

  function clearSaveTimer() {
    if (saveTimer.current === null) return
    window.clearTimeout(saveTimer.current)
    saveTimer.current = null
  }

  function saveDraftVersion(version: number, value: VideoGenDraft): Promise<void> {
    if (activeSave.current?.version === version) return activeSave.current.promise
    const operation = saveQueue.current.catch(() => undefined).then(async () => {
      if (currentProjectId.current !== projectId || currentNodeId.current !== node.id) {
        throw new Error('PROJECT_CHANGED: 工程已切换，未保存旧工程参数。')
      }
      if (version !== editVersion.current) return
      const spec = resolveModelSpec(value.model, catalog)
      const err = draftError(value, spec, catalog)
      if (err) throw new Error(err)
      if (!saveCallback.current) return
      setSaveState('saving')
      setSaveError('')
      const synced = await saveCallback.current(
        node.id,
        node.title,
        paramsFromDraft(value, hasFrameConstraintRef.current, hasAnyImageSlotRef.current),
        projectId,
      )
      if (version === editVersion.current && currentProjectId.current === projectId && currentNodeId.current === node.id) {
        savedVersion.current = version
        setSaveState(synced === false ? 'sync' : 'saved')
      }
    }).catch((failure: unknown) => {
      if (version === editVersion.current && currentProjectId.current === projectId && currentNodeId.current === node.id) {
        setSaveState('error')
        setSaveError(messageOf(failure))
      }
      throw failure
    })
    saveQueue.current = operation.catch(() => undefined)
    activeSave.current = { version, promise: operation }
    void operation.finally(() => {
      if (activeSave.current?.version === version) activeSave.current = null
    }).catch(() => undefined)
    return operation
  }

  async function flushSave(): Promise<boolean> {
    clearSaveTimer()
    while (savedVersion.current < editVersion.current) {
      if (currentProjectId.current !== projectId || currentNodeId.current !== node.id) {
        throw new Error('PROJECT_CHANGED: 工程已切换，已取消旧工程参数保存。')
      }
      const version = editVersion.current
      const value = latestDraft.current
      const spec = resolveModelSpec(value.model, catalog)
      const err = draftError(value, spec, catalog)
      if (err) throw new Error(err)
      await saveDraftVersion(version, value)
    }
    if (
      savedVersion.current === editVersion.current
      && needsConstraintParamSync(nodeRef.current, hasFrameConstraintRef.current, hasAnyImageSlotRef.current)
    ) {
      const value = latestDraft.current
      const spec = resolveModelSpec(value.model, catalog)
      const err = draftError(value, spec, catalog)
      if (err) throw new Error(err)
      const version = editVersion.current + 1
      editVersion.current = version
      await saveDraftVersion(version, value)
    }
    return true
  }
  flushCallback.current = flushSave

  useEffect(() => {
    const next = draftFromNode(node, hasFrameConstraint, hasAnyImageSlot)
    const identityChanged = identity.current.projectId !== projectId || identity.current.nodeId !== node.id
    if (identityChanged) {
      identity.current = { projectId, nodeId: node.id }
      clearSaveTimer()
      editVersion.current = 0
      savedVersion.current = 0
      latestDraft.current = next
      setDraft(next)
      setSaveState('saved')
      setSaveError('')
      setReads({})
      inFlight.current.clear()
      setConfirmPreview(null)
      setOpError('')
      setMediaLoadError('')
      setSelectedVersionNum(latestVersion?.n ?? null)
      prevVersionCount.current = versions.length
      return
    }
    if (savedVersion.current === editVersion.current && saveState !== 'error') {
      latestDraft.current = next
      setDraft(next)
    }
  }, [projectId, node.id, node.params, hasFrameConstraint, hasAnyImageSlot, saveState])

  useEffect(() => {
    if (!onRegisterNodeDraftFlush || !projectId) return undefined
    return onRegisterNodeDraftFlush(node.id, projectId, () => flushCallback.current())
  }, [node.id, onRegisterNodeDraftFlush, projectId])

  useEffect(() => () => clearSaveTimer(), [])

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

  const loadVersion = useCallback((version: AssetVersion, retry = false) => {
    const key = versionKey(projectId, id, version)
    if (!retry && (readsRef.current[key]?.status === 'ready' || readsRef.current[key]?.status === 'loading' || inFlight.current.has(key))) {
      return
    }
    if (!onGetNodeAssetVersion || !projectId) {
      setReads((current) => ({ ...current, [key]: { status: 'error', error: '视频版本读取接口不可用。' } }))
      return
    }
    inFlight.current.add(key)
    setReads((current) => ({ ...current, [key]: { status: 'loading' } }))
    const requestScope = `${projectId}:${id}`
    void onGetNodeAssetVersion(id, version.n, projectId).then((detail) => {
      if (currentProjectId.current !== projectId || currentNodeId.current !== id || `${currentProjectId.current}:${currentNodeId.current}` !== requestScope) return
      if (detail.nodeId !== id || detail.version.n !== version.n || detail.version.artifactId !== version.artifactId) {
        throw new Error('返回的视频版本与请求不匹配。')
      }
      setReads((current) => ({ ...current, [key]: { status: 'ready', detail } }))
    }).catch((failure: unknown) => {
      if (`${currentProjectId.current}:${currentNodeId.current}` !== requestScope) return
      setReads((current) => ({ ...current, [key]: { status: 'error', error: messageOf(failure) } }))
    }).finally(() => inFlight.current.delete(key))
  }, [id, onGetNodeAssetVersion, projectId])

  useEffect(() => {
    setMediaLoadError('')
  }, [projectId, id, previewVersion?.n, previewVersion?.artifactId])

  useEffect(() => {
    if (previewVersion) loadVersion(previewVersion)
  }, [previewVersion?.n, previewVersion?.artifactId, loadVersion])

  const closeConfirmDialog = useCallback((restoreFocus = true) => {
    if (startBusy) return
    setConfirmPreview(null)
    if (restoreFocus) {
      scheduleFocus(() => previewTriggerRef.current?.focus())
    }
  }, [startBusy])

  const confirmOpen = Boolean(confirmPreview)
  const confirmCredentialConfigured = Boolean(confirmPreview?.credentialConfigured)

  useEffect(() => {
    if (!confirmOpen) return
    const dialog = confirmDialogRef.current
    if (!dialog) return
    scheduleFocus(() => {
      if (!confirmCredentialConfigured) {
        const input = dialog.querySelector<HTMLInputElement>('input[type="password"]')
        if (input && !input.disabled) {
          input.focus()
          return
        }
      }
      const confirmBtn = dialog.querySelector<HTMLButtonElement>('.agent-run-input-confirm:not(:disabled)')
      if (confirmBtn) {
        confirmBtn.focus()
        return
      }
      const fallback = dialog.querySelector<HTMLElement>('button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex="-1"])')
      fallback?.focus()
    })
  }, [confirmOpen, confirmCredentialConfigured])

  function handleConfirmDialogKeyDown(event: ReactKeyboardEvent<HTMLElement>) {
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      closeConfirmDialog(true)
      return
    }
    if (event.key !== 'Tab') return
    const focusable = [...event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])')]
    if (!focusable.length) {
      event.preventDefault()
      return
    }
    const first = focusable[0]
    const last = focusable[focusable.length - 1]
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault()
      first.focus()
    }
  }

  function updateDraft(patch: Partial<VideoGenDraft>, immediate = false) {
    const next = { ...latestDraft.current, ...patch }
    latestDraft.current = next
    setDraft(next)
    const version = editVersion.current + 1
    editVersion.current = version
    setSaveState('dirty')
    setSaveError('')
    clearSaveTimer()
    if (composing.current) return
    const nextSpec = resolveModelSpec(next.model, catalog)
    if (draftError(next, nextSpec, catalog)) return
    if (immediate) {
      void saveDraftVersion(version, next).catch(() => undefined)
    } else {
      saveTimer.current = window.setTimeout(() => {
        saveTimer.current = null
        void saveDraftVersion(version, latestDraft.current).catch(() => undefined)
      }, PARAM_SAVE_DEBOUNCE_MS)
    }
  }

  const activeTask = isMediaTaskActiveStatus(latestTask?.status) ? latestTask : undefined
  const nodeBusyLocked = runningLocked || Boolean(activeTask)
  const editingDisabled = runningLocked || node.locked || paramsEditingDisabled || Boolean(activeTask)
  const previewDisabled = editingDisabled || previewBusy || startBusy || Boolean(validationError)

  const supportedResolutions = activeSpec.capabilities.supportedResolutions ?? [
    VideoResolution.VideoResolution480p,
    VideoResolution.VideoResolution720p,
    VideoResolution.VideoResolution1080p,
  ]
  const rawRatios = activeSpec.capabilities.supportedAspectRatios ?? [
    VideoAspectRatio.VideoRatio16x9,
    VideoAspectRatio.VideoRatio9x16,
    VideoAspectRatio.VideoRatio1x1,
    VideoAspectRatio.VideoRatioAdaptive,
  ]
  const selectableRatios = hasAnyImageSlot
    ? rawRatios
    : rawRatios.filter((ratio) => ratio !== VideoAspectRatio.VideoRatioAdaptive)

  const isBuiltinModel = catalog.some((item) => item.id === draft.model)
  const modelSelectValue = isBuiltinModel ? draft.model : CUSTOM_EP_SELECT_VALUE

  const previewKey = previewVersion ? versionKey(projectId, id, previewVersion) : ''
  const previewRead = previewKey ? reads[previewKey] : undefined
  const previewManifest = previewRead?.status === 'ready' && previewRead.detail
    ? parseVideoManifest(previewRead.detail.payload)
    : null

  const statusText = activeTask
    ? taskStatusLabel(activeTask.status)
    : runningLocked
      ? '运行中 · 只读'
      : node.stale
        ? '上游已变化'
        : latestVersion
          ? `v${latestVersion.n}`
          : '待生成'

  async function handleOpenPreviewConfirm() {
    if (previewDisabled || !projectId) return
    setPreviewBusy(true)
    setOpError('')
    try {
      if (onFlushUpstreamPrompts) {
        const flushedUpstream = await onFlushUpstreamPrompts(id, projectId)
        if (!flushedUpstream) {
          setOpError('请等待上游提示词同步完成后再生成视频。')
          return
        }
      }
      await flushSave()
      const preview = await mediaGenAPI.previewVideoGen({
        projectId,
        nodeId: id,
      })
      if (currentProjectId.current !== projectId || currentNodeId.current !== id) return
      setInlineAPIKey('')
      setKeyError('')
      setConfirmPreview(preview)
    } catch (failure) {
      if (currentProjectId.current === projectId && currentNodeId.current === id) {
        setOpError(messageOf(failure))
      }
    } finally {
      if (currentProjectId.current === projectId && currentNodeId.current === id) {
        setPreviewBusy(false)
      }
    }
  }

  async function handleSaveInlineKey() {
    const trimmed = inlineAPIKey.trim()
    if (!trimmed || keyBusy || !confirmPreview) return
    setKeyBusy(true)
    setKeyError('')
    try {
      const cred = await mediaGenAPI.setProviderAPIKey({
        provider: confirmPreview.provider || 'seedance',
        apiKey: trimmed,
      })
      useMediaTaskStore.getState().setCredentialStatus(cred)
      setInlineAPIKey('')
      const refreshed = await mediaGenAPI.previewVideoGen({ projectId, nodeId: id })
      if (currentProjectId.current === projectId && currentNodeId.current === id) {
        setConfirmPreview(refreshed)
      }
    } catch (failure) {
      setKeyError(messageOf(failure))
    } finally {
      setKeyBusy(false)
    }
  }

  async function handleConfirmStart() {
    if (!confirmPreview || startBusy || !projectId) return
    setStartBusy(true)
    setOpError('')
    try {
      const task = await mediaGenAPI.startVideoGen({
        projectId,
        nodeId: id,
      })
      if (currentProjectId.current !== projectId || currentNodeId.current !== id) return
      useMediaTaskStore.getState().upsertTask(task)
      setConfirmPreview(null)
      scheduleFocus(() => previewTriggerRef.current?.focus())
    } catch (failure) {
      if (currentProjectId.current !== projectId || currentNodeId.current !== id) return
      setOpError(messageOf(failure))
      setConfirmPreview(null)
      scheduleFocus(() => previewTriggerRef.current?.focus())
    } finally {
      setStartBusy(false)
    }
  }

  async function handleCancelTask() {
    if (!activeTask || cancelBusy || !projectId) return
    setCancelBusy(true)
    setOpError('')
    try {
      const updated = await mediaGenAPI.cancelVideoTask(activeTask.id, projectId)
      if (currentProjectId.current !== projectId || currentNodeId.current !== id) return
      useMediaTaskStore.getState().upsertTask(updated)
    } catch (failure) {
      if (currentProjectId.current !== projectId || currentNodeId.current !== id) return
      setOpError(`取消失败：${messageOf(failure)}`)
    } finally {
      setCancelBusy(false)
    }
  }

  async function handleChainTailFrame() {
    if (!previewVersion || chainBusy || nodeBusyLocked || mutationsDisabled || !projectId) return
    setChainBusy(true)
    setOpError('')
    try {
      const result = await mediaGenAPI.chainTailFrameToVideoGen({
        projectId,
        videoNodeId: id,
        sourceVideoVersion: previewVersion.n,
        extractMode: FrameExtractMode.FrameExtractLast,
        atMs: 0,
        format: FrameImageFormat.FrameFormatPNG,
        createNextVideoGen: createNextVideoGen,
      })
      if (currentProjectId.current !== projectId || currentNodeId.current !== id) return
      const focusTargetId = result.nextVideoNode?.id ?? result.imageNode.id
      if (onSyncGraphReceipt) {
        await onSyncGraphReceipt(
          {
            projectId: result.project.id,
            projectRevision: result.project.revision,
            nodeId: focusTargetId,
          },
          '提取尾帧接续',
          focusTargetId,
        )
      } else {
        onLocateNode?.(focusTargetId)
      }
    } catch (failure) {
      if (currentProjectId.current === projectId && currentNodeId.current === id) {
        setOpError(`尾帧接续失败：${messageOf(failure)}`)
      }
    } finally {
      if (currentProjectId.current === projectId && currentNodeId.current === id) {
        setChainBusy(false)
      }
    }
  }

  return (
    <>
      <NodeResizeHandles nodeId={id} visible={selected && !node.collapsed} disabled={mutationsDisabled} />
      <article className={`canvas-node video-gen-node${pathHighlighted ? ' is-path' : ''}${nodeBusyLocked ? ' is-running-locked' : ''}${node.locked ? ' is-content-locked' : ''}${node.stale ? ' is-stale' : ''}${node.collapsed ? ' is-collapsed' : ''}`}>
        {TARGET_SLOT_HANDLES.map((slot) => (
          <Handle
            key={slot.id}
            id={slot.id}
            type="target"
            position={Position.Left}
            isConnectable={!nodeBusyLocked}
            isConnectableStart={false}
            isConnectableEnd={!nodeBusyLocked}
            aria-label={`连接到 ${node.title} ${slot.label}槽位`}
            data-slot-role={slot.role}
            className={`node-input-handle video-gen-slot-handle ${slot.className}`}
          />
        ))}

        <header className="canvas-node-head" tabIndex={-1}>
          <span className="canvas-node-kind video-gen-kind">视频生成</span>
          <strong title={node.title}>{node.title}</strong>
          <span className="canvas-node-status" role="status">{statusText}</span>
          {!node.collapsed ? <NodeSizeControl node={node} disabled={mutationsDisabled} onApply={data.onSetNodeLayout} /> : null}
          <NodeCollapseControl node={node} disabled={mutationsDisabled} onToggle={data.onSetNodeCollapsed} />
        </header>

        <div id={`node-content-${node.id}`} className="canvas-node-content video-gen-node-content nowheel" hidden={Boolean(node.collapsed)}>
          <div className="video-gen-slot-rail" aria-label="输入槽位状态">
            {TARGET_SLOT_HANDLES.map((slot) => {
              const matched = incomingSlotEdges.filter((edge) => edge.edgeRole === slot.role)
              const hasUnbound = matched.some((edge) => isVersionedSourceType(edge.sourceType) && edge.sourceVersion < 1)
              const boundText = matched.length === 0
                ? '未连'
                : matched.map((edge) => (
                  isVersionedSourceType(edge.sourceType) && edge.sourceVersion < 1
                    ? `${edge.sourceTitle} (未绑定版本)`
                    : `${edge.sourceTitle}${edge.sourceVersion > 0 ? ` v${edge.sourceVersion}` : ''}`
                )).join('、')
              return (
                <div className={`video-gen-slot-pill${matched.length ? (hasUnbound ? ' is-unbound' : ' is-connected') : ''}`} key={slot.id}>
                  <span>{slot.label}</span>
                  <small title={boundText}>{boundText}</small>
                </div>
              )
            })}
          </div>
          {incomingSlotEdges.some((edge) => isVersionedSourceType(edge.sourceType) && edge.sourceVersion < 1) ? (
            <p className="canvas-node-hint multimodal-unbound-hint">
              存在未绑定版本的输入边，请点击画布连线固定版本后再生成。
            </p>
          ) : null}

          <div className="multimodal-section nodrag">
            <div className="multimodal-inline-row">
              <label className="multimodal-field-grow">
                <span className="multimodal-field-label">Seedance 模型</span>
                <select
                  aria-label="Seedance 模型"
                  className="multimodal-select"
                  value={modelSelectValue}
                  disabled={editingDisabled}
                  onChange={(event) => {
                    const value = event.currentTarget.value
                    if (value === CUSTOM_EP_SELECT_VALUE) {
                      updateDraft({ model: draft.model.startsWith('ep-') ? draft.model : 'ep-' })
                      return
                    }
                    const nextSpec = resolveModelSpec(value, catalog)
                    const nextRes = nextSpec.capabilities.supportedResolutions?.includes(draft.resolution)
                      ? draft.resolution
                      : nextSpec.defaultResolution
                    const curDur = Number(draft.durationSec)
                    const nextDur = curDur === -1
                      ? (nextSpec.capabilities.supportsAutoDuration ? '-1' : String(nextSpec.defaultDurationSec))
                      : (curDur >= nextSpec.capabilities.minDurationSec && curDur <= nextSpec.capabilities.maxDurationSec
                        ? draft.durationSec
                        : String(nextSpec.defaultDurationSec))
                    updateDraft({ model: value, resolution: nextRes, durationSec: nextDur }, true)
                  }}
                >
                  {catalog.map((spec) => (
                    <option key={spec.id} value={spec.id}>{spec.displayName}</option>
                  ))}
                  <option value={CUSTOM_EP_SELECT_VALUE}>自定义接入点 (ep-*)</option>
                </select>
              </label>
            </div>

            {modelSelectValue === CUSTOM_EP_SELECT_VALUE ? (
              <label className="multimodal-field-grow">
                <span className="multimodal-field-label">Ark Endpoint ID</span>
                <input
                  type="text"
                  aria-label="自定义接入点 ID"
                  className="multimodal-input"
                  value={draft.model}
                  disabled={editingDisabled}
                  placeholder="ep-xxxxxxxx"
                  onChange={(event) => updateDraft({ model: event.currentTarget.value })}
                />
              </label>
            ) : null}

            <div className="multimodal-inline-row">
              <label className="multimodal-field-grow">
                <span className="multimodal-field-label">分辨率</span>
                <select
                  aria-label="视频分辨率"
                  className="multimodal-select"
                  value={draft.resolution}
                  disabled={editingDisabled}
                  onChange={(event) => updateDraft({ resolution: event.currentTarget.value as VideoResolution }, true)}
                >
                  {supportedResolutions.map((res) => <option key={res} value={res}>{res}</option>)}
                </select>
              </label>

              <label className="multimodal-field-grow">
                <span className="multimodal-field-label">宽高比</span>
                <select
                  aria-label="视频宽高比"
                  className="multimodal-select"
                  value={hasFrameConstraint ? VideoAspectRatio.VideoRatioAdaptive : draft.aspectRatio}
                  disabled={editingDisabled || hasFrameConstraint}
                  onChange={(event) => updateDraft({ aspectRatio: event.currentTarget.value as VideoAspectRatio }, true)}
                >
                  {hasFrameConstraint ? (
                    <option value={VideoAspectRatio.VideoRatioAdaptive}>adaptive (首尾帧锁定)</option>
                  ) : (
                    selectableRatios.map((ratio) => <option key={ratio} value={ratio}>{ratio}</option>)
                  )}
                </select>
              </label>

              <label className="multimodal-field-grow">
                <span className="multimodal-field-label">时长(秒)</span>
                <input
                  type="number"
                  aria-label="视频时长(秒)"
                  className="multimodal-input"
                  value={draft.durationSec}
                  min={activeSpec.capabilities.supportsAutoDuration ? -1 : activeSpec.capabilities.minDurationSec}
                  max={activeSpec.capabilities.maxDurationSec}
                  disabled={editingDisabled}
                  onChange={(event) => updateDraft({ durationSec: event.currentTarget.value })}
                />
              </label>
            </div>

            <label className="multimodal-field-grow">
              <span className="multimodal-field-label">节点提示词（将与上游 Prompt 合并）</span>
              <textarea
                aria-label="视频生成提示词"
                className="multimodal-textarea"
                value={draft.instruction}
                disabled={editingDisabled}
                placeholder="描述镜头运动、光影与主体动作…"
                onCompositionStart={() => { composing.current = true }}
                onCompositionEnd={(event) => {
                  composing.current = false
                  updateDraft({ instruction: event.currentTarget.value })
                }}
                onChange={(event) => updateDraft({ instruction: event.currentTarget.value })}
              />
            </label>

            <details className="video-gen-advanced">
              <summary>高级参数（Seed / 声画 / 水印）</summary>
              <div className="multimodal-inline-row">
                <label className="multimodal-field-grow">
                  <span className="multimodal-field-label">Seed（可选）</span>
                  <input
                    type="number"
                    aria-label="Seed"
                    className="multimodal-input"
                    value={draft.seed}
                    disabled={editingDisabled}
                    placeholder="留空随机"
                    onChange={(event) => updateDraft({ seed: event.currentTarget.value })}
                  />
                </label>
                <label className="multimodal-check">
                  <input
                    type="checkbox"
                    checked={draft.generateAudio}
                    disabled={editingDisabled || !activeSpec.capabilities.supportsGenerateAudio}
                    onChange={(event) => updateDraft({ generateAudio: event.currentTarget.checked }, true)}
                  />
                  <span>声画同生</span>
                </label>
                <label className="multimodal-check">
                  <input
                    type="checkbox"
                    checked={draft.watermark}
                    disabled={editingDisabled}
                    onChange={(event) => updateDraft({ watermark: event.currentTarget.checked }, true)}
                  />
                  <span>水印</span>
                </label>
              </div>
            </details>

            <div className="multimodal-meta-row">
              <span>{saveState === 'saving' ? '正在保存参数…' : saveState === 'dirty' ? '有未保存参数' : '参数已保存'}</span>
              {hasFrameConstraint ? <span>首/尾帧模式已自动锁定 adaptive</span> : null}
            </div>
            {validationError ? <p className="multimodal-inline-error" role="alert">{validationError}</p> : null}
            {saveError ? <p className="multimodal-inline-error" role="alert">{saveError}</p> : null}
          </div>

          <div className="video-gen-actions nodrag">
            <button
              ref={previewTriggerRef}
              type="button"
              className="multimodal-action-btn"
              disabled={previewDisabled}
              onClick={() => void handleOpenPreviewConfirm()}
            >
              {previewBusy ? '正在校验参数…' : latestVersion ? '重新抽卡生成新版本' : '预览参数并生成视频'}
            </button>
            {activeTask ? (
              <button
                type="button"
                className="multimodal-mini-btn video-gen-cancel-btn"
                disabled={cancelBusy}
                onClick={() => void handleCancelTask()}
              >
                {cancelBusy ? '取消中…' : '取消生成'}
              </button>
            ) : null}
          </div>

          {latestTask ? (
            <div className={`video-gen-task-status is-${latestTask.status}`} role="status">
              <strong>{taskStatusLabel(latestTask.status)}</strong>
              {latestTask.providerTaskId ? <span className="mono">{latestTask.providerTaskId}</span> : null}
              {latestTask.error ? <p>{latestTask.errorCode ? `[${latestTask.errorCode}] ` : ''}{latestTask.error}</p> : null}
            </div>
          ) : null}

          {opError ? <p className="multimodal-inline-error" role="alert">{opError}</p> : null}

          {versions.length > 0 && previewVersion ? (
            <div className="video-gen-result-box nodrag">
              {versions.length > 1 ? (
                <div className="multimodal-version-bar" role="group" aria-label="视频版本抽卡切换">
                  {versions.map((ver) => (
                    <button
                      key={ver.n}
                      type="button"
                      className={`multimodal-version-pill${previewVersion.n === ver.n ? ' is-active' : ''}`}
                      aria-pressed={previewVersion.n === ver.n}
                      onClick={() => setSelectedVersionNum(ver.n)}
                    >
                      v{ver.n}
                    </button>
                  ))}
                </div>
              ) : null}

              {previewRead?.status === 'loading' ? <p className="canvas-node-hint" role="status">正在读取视频 v{previewVersion.n}…</p> : null}
              {previewRead?.status === 'error' ? (
                <div className="multimodal-inline-error" role="alert">
                  <span>读取失败：{previewRead.error}</span>
                  <button type="button" className="multimodal-mini-btn" onClick={() => loadVersion(previewVersion, true)}>重试</button>
                </div>
              ) : null}

              {previewRead?.status === 'ready' && !previewManifest ? (
                <div className="multimodal-inline-error" role="alert">
                  <span>视频清单格式无效，无法预览。</span>
                </div>
              ) : null}

              {previewManifest ? (
                <>
                  {mediaLoadError ? (
                    <div className="multimodal-inline-error" role="alert">
                      <span>{mediaLoadError}</span>
                      <button
                        type="button"
                        className="multimodal-mini-btn"
                        onClick={() => {
                          setMediaLoadError('')
                          setMediaReloadNonce((value) => value + 1)
                        }}
                      >
                        重试加载
                      </button>
                    </div>
                  ) : (
                    <video
                      key={`${id}:${previewVersion.n}:${previewVersion.artifactId}:${mediaReloadNonce}`}
                      className="video-gen-player"
                      controls
                      preload="metadata"
                      poster={previewManifest.firstFrameThumbArtifactId
                        ? buildNodeMediaUrl(projectId, id, previewVersion.n, previewVersion.artifactId, 'first_thumb')
                        : undefined}
                      src={buildNodeMediaUrl(projectId, id, previewVersion.n, previewVersion.artifactId, 'primary')}
                      onLoadedMetadata={() => setMediaLoadError('')}
                      onError={() => setMediaLoadError('本地视频流加载失败，请检查媒体产物完整性。')}
                    />
                  )}
                  <div className="multimodal-meta-row">
                    <span>
                      {previewManifest.stream?.video?.width ?? 0} × {previewManifest.stream?.video?.height ?? 0}
                    </span>
                    <span>
                      {((previewManifest.stream?.durationMs ?? 0) / 1000).toFixed(1)}s · {previewManifest.resolution}
                    </span>
                    <span>{previewManifest.aspectRatio}</span>
                  </div>
                </>
              ) : null}

              <div className="video-gen-chain-row">
                <label className="multimodal-check">
                  <input
                    type="checkbox"
                    checked={createNextVideoGen}
                    disabled={chainBusy || nodeBusyLocked || mutationsDisabled}
                    onChange={(event) => setCreateNextVideoGen(event.currentTarget.checked)}
                  />
                  <span>同时创建下一镜</span>
                </label>
                <button
                  type="button"
                  className="multimodal-mini-btn"
                  disabled={chainBusy || nodeBusyLocked || mutationsDisabled}
                  onClick={() => void handleChainTailFrame()}
                >
                  {chainBusy ? '正在提取尾帧…' : '提取尾帧接续下一镜'}
                </button>
              </div>
            </div>
          ) : null}
        </div>

        <Handle
          id="video_gen-output"
          type="source"
          position={Position.Right}
          isConnectable={!nodeBusyLocked}
          isConnectableStart={!nodeBusyLocked}
          isConnectableEnd={false}
          aria-label={`${node.title} 输出端口`}
          className="node-output-handle"
        />
      </article>

      {confirmPreview && typeof document !== 'undefined' ? createPortal(
        <div
          className="video-gen-confirm-backdrop"
          role="presentation"
          onMouseDown={(event) => {
            if (event.target === event.currentTarget && !startBusy) closeConfirmDialog(true)
          }}
        >
          <section
            ref={confirmDialogRef}
            className="video-gen-confirm-dialog"
            role="dialog"
            aria-modal="true"
            aria-labelledby={`video-gen-confirm-title-${id}`}
            onKeyDown={handleConfirmDialogKeyDown}
          >
            <header className="video-gen-confirm-head">
              <div>
                <p className="agent-run-input-kicker">PAID VIDEO GENERATION</p>
                <h2 id={`video-gen-confirm-title-${id}`}>确认提交视频生成参数</h2>
              </div>
              <button
                type="button"
                className="agent-run-input-close"
                disabled={startBusy}
                aria-label="关闭确认窗口"
                onClick={() => closeConfirmDialog(true)}
              >
                ×
              </button>
            </header>

            <p className="video-gen-confirm-notice">
              此操作将向远端视频模型提交一次付费异步生成；上游后续更改绝不会自动级联重跑此节点。
            </p>

            <dl className="video-gen-confirm-summary">
              <div><dt>模型</dt><dd>{confirmPreview.modelDisplayName} ({confirmPreview.model})</dd></div>
              <div><dt>规格</dt><dd>{confirmPreview.resolution} · {confirmPreview.aspectRatio} · {confirmPreview.durationSec === -1 ? '智能时长 (-1)' : `${confirmPreview.durationSec}s`}</dd></div>
              <div><dt>声画 / 水印</dt><dd>{confirmPreview.generateAudio ? '开启音频' : '无音频'} · {confirmPreview.watermark ? '含水印' : '无水印'}</dd></div>
              <div><dt>提示词</dt><dd className="video-gen-confirm-prompt">{confirmPreview.prompt}</dd></div>
            </dl>

            {confirmPreview.slots?.length ? (
              <div className="video-gen-confirm-slots">
                <strong>已绑定输入槽位</strong>
                <ul>
                  {confirmPreview.slots.map((slot) => (
                    <li key={slot.edgeId}>
                      <span>{edgeRoleLabel(slot.edgeRole)}</span>
                      <small>{slot.summary}</small>
                    </li>
                  ))}
                </ul>
              </div>
            ) : null}

            {!confirmPreview.credentialConfigured ? (
              <div className="video-gen-confirm-secret" role="alert">
                <strong>尚未配置 {confirmPreview.provider} API Key</strong>
                <p>密钥将通过 Windows DPAPI 加密存放在本地 data/secrets.dpapi，不会写入工程或日志。</p>
                <div className="multimodal-inline-row">
                  <input
                    type="password"
                    aria-label="输入 Seedance API Key"
                    className="multimodal-input"
                    value={inlineAPIKey}
                    disabled={keyBusy}
                    placeholder="输入火山方舟 Ark API Key"
                    onChange={(event) => setInlineAPIKey(event.currentTarget.value)}
                  />
                  <button
                    type="button"
                    className="multimodal-mini-btn"
                    disabled={keyBusy || !inlineAPIKey.trim()}
                    onClick={() => void handleSaveInlineKey()}
                  >
                    {keyBusy ? '保存中…' : '保存密钥'}
                  </button>
                </div>
                {keyError ? <p className="multimodal-inline-error">{keyError}</p> : null}
              </div>
            ) : null}

            <footer className="video-gen-confirm-actions">
              <button
                type="button"
                className="agent-run-input-cancel"
                disabled={startBusy}
                onClick={() => closeConfirmDialog(true)}
              >
                取消
              </button>
              <button
                type="button"
                className="agent-run-input-confirm"
                disabled={startBusy || !confirmPreview.credentialConfigured}
                onClick={() => void handleConfirmStart()}
              >
                {startBusy ? '正在提交…' : '确认并提交生成'}
              </button>
            </footer>
          </section>
        </div>,
        document.body,
      ) : null}
    </>
  )
})
