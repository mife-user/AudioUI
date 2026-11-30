import { memo, useCallback, useEffect, useRef, useState } from 'react'
import { Handle, Position, type NodeProps } from '@xyflow/react'
import type { AssetVersion, AssetVersionDetail } from '../../bindings/audio-ui/internal/domain/entity'
import { FrameExtractMode, FrameImageFormat } from '../../bindings/audio-ui/internal/domain/valueobject'
import { buildNodeMediaUrl, mediaGenAPI as defaultMediaGenAPI } from '../api/mediagen'
import { nodeHandleLayoutKey, type CanvasFlowNode } from './flowModel'
import { NodeCollapseControl, NodeResizeHandles, NodeSizeControl } from './NodeLayoutControls'
import { useMeasuredNodeHandles } from './useMeasuredNodeHandles'

type ImageAssetManifestPayload = {
  mediaArtifactId: string
  sourceMode: string
  format: string
  mimeType: string
  width: number
  height: number
  sizeBytes: number
  originalFilename?: string
  sourceNodeId?: string
  sourceVideoVersion?: number
  extractMode?: string
  extractAtMs?: number
}

type AssetReadState = {
  status: 'loading' | 'ready' | 'error'
  detail?: AssetVersionDetail
  error?: string
}

function messageOf(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

function versionKey(projectId: string, nodeId: string, version: AssetVersion): string {
  return `${projectId}:${nodeId}:${version.n}:${version.artifactId}`
}

function parseImageManifest(payload: string): ImageAssetManifestPayload | null {
  try {
    const raw: unknown = JSON.parse(payload)
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null
    const obj = raw as Record<string, unknown>
    if (typeof obj.mediaArtifactId !== 'string' || typeof obj.width !== 'number' || typeof obj.height !== 'number') {
      return null
    }
    return {
      mediaArtifactId: obj.mediaArtifactId,
      sourceMode: typeof obj.sourceMode === 'string' ? obj.sourceMode : '',
      format: typeof obj.format === 'string' ? obj.format : '',
      mimeType: typeof obj.mimeType === 'string' ? obj.mimeType : '',
      width: obj.width,
      height: obj.height,
      sizeBytes: typeof obj.sizeBytes === 'number' ? obj.sizeBytes : 0,
      originalFilename: typeof obj.originalFilename === 'string' ? obj.originalFilename : undefined,
      sourceNodeId: typeof obj.sourceNodeId === 'string' ? obj.sourceNodeId : undefined,
      sourceVideoVersion: typeof obj.sourceVideoVersion === 'number' ? obj.sourceVideoVersion : undefined,
      extractMode: typeof obj.extractMode === 'string' ? obj.extractMode : undefined,
      extractAtMs: typeof obj.extractAtMs === 'number' ? obj.extractAtMs : undefined,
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

export const ImageNode = memo(function ImageNode({ id, data, selected }: NodeProps<CanvasFlowNode>) {
  const {
    node,
    projectId = '',
    runningLocked,
    pathHighlighted,
    mutationsDisabled,
    incomingSlotEdges = [],
    mediaGenAPI = defaultMediaGenAPI,
    onGetNodeAssetVersion,
    onSyncGraphReceipt,
  } = data

  const requiredHandles = [
    { id: 'image-input', type: 'target' as const },
    { id: 'image-output', type: 'source' as const },
  ]
  useMeasuredNodeHandles(id, nodeHandleLayoutKey('image', data), projectId, requiredHandles, data.onNodeHandlesMeasured)

  const versions = node.assetVersions ?? []
  const latestVersion = versions[versions.length - 1]
  const [selectedVersionNum, setSelectedVersionNum] = useState<number | null>(latestVersion?.n ?? null)
  const prevVersionCount = useRef(versions.length)
  const [reads, setReads] = useState<Record<string, AssetReadState>>({})
  const readsRef = useRef(reads)
  readsRef.current = reads
  const inFlight = useRef(new Set<string>())
  const scopeRef = useRef(`${projectId}:${id}`)
  scopeRef.current = `${projectId}:${id}`

  const imageParams = node.params.image
  const [localPath, setLocalPath] = useState('')
  const [extractMode, setExtractMode] = useState<FrameExtractMode>(imageParams?.extractMode || FrameExtractMode.FrameExtractLast)
  const [atMs, setAtMs] = useState<number>(imageParams?.atMs ?? 0)
  const [format, setFormat] = useState<FrameImageFormat>(imageParams?.format || FrameImageFormat.FrameFormatPNG)
  const [busyOp, setBusyOp] = useState<'import' | 'extract' | null>(null)
  const [opError, setOpError] = useState('')
  const [mediaLoadError, setMediaLoadError] = useState('')
  const [mediaReloadNonce, setMediaReloadNonce] = useState(0)

  useEffect(() => {
    setReads({})
    inFlight.current.clear()
    setOpError('')
    setMediaLoadError('')
    setBusyOp(null)
    setSelectedVersionNum(latestVersion?.n ?? null)
    prevVersionCount.current = versions.length
  }, [projectId, id])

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
      setReads((current) => ({ ...current, [key]: { status: 'error', error: '图像版本读取接口不可用。' } }))
      return
    }
    inFlight.current.add(key)
    setReads((current) => ({ ...current, [key]: { status: 'loading' } }))
    const requestScope = `${projectId}:${id}`
    void onGetNodeAssetVersion(id, version.n, projectId).then((detail) => {
      if (scopeRef.current !== requestScope) return
      if (detail.nodeId !== id || detail.version.n !== version.n || detail.version.artifactId !== version.artifactId) {
        throw new Error('返回的图像版本与请求不匹配。')
      }
      setReads((current) => ({ ...current, [key]: { status: 'ready', detail } }))
    }).catch((failure: unknown) => {
      if (scopeRef.current !== requestScope) return
      setReads((current) => ({ ...current, [key]: { status: 'error', error: messageOf(failure) } }))
    }).finally(() => inFlight.current.delete(key))
  }, [id, onGetNodeAssetVersion, projectId])

  useEffect(() => {
    setMediaLoadError('')
  }, [projectId, id, previewVersion?.n, previewVersion?.artifactId])

  useEffect(() => {
    if (previewVersion) loadVersion(previewVersion)
  }, [previewVersion?.n, previewVersion?.artifactId, loadVersion])

  const previewKey = previewVersion ? versionKey(projectId, id, previewVersion) : ''
  const previewRead = previewKey ? reads[previewKey] : undefined
  const previewManifest = previewRead?.status === 'ready' && previewRead.detail
    ? parseImageManifest(previewRead.detail.payload)
    : null

  const videoInputEdges = incomingSlotEdges.filter((edge) => edge.sourceType === 'video_gen')
  const videoInputEdge = videoInputEdges[0]
  const opDisabled = runningLocked || node.locked || mutationsDisabled || busyOp !== null
  const statusText = runningLocked
    ? '运行中 · 只读'
    : node.stale
      ? '上游已变化'
      : latestVersion
        ? `v${latestVersion.n}`
        : '空图像'

  async function handleBrowse() {
    if (opDisabled || !mediaGenAPI.pickLocalImageFile) return
    setOpError('')
    try {
      const picked = await mediaGenAPI.pickLocalImageFile()
      if (picked) setLocalPath(picked)
    } catch (failure) {
      setOpError(`打开文件选择器失败：${messageOf(failure)}`)
    }
  }

  async function handleImport() {
    const trimmed = localPath.trim()
    if (opDisabled || !trimmed || !projectId) return
    setBusyOp('import')
    setOpError('')
    try {
      const receipt = await mediaGenAPI.importLocalImage({
        projectId,
        nodeId: id,
        sourcePath: trimmed,
      })
      if (scopeRef.current !== `${projectId}:${id}`) return
      if (onSyncGraphReceipt) await onSyncGraphReceipt(receipt, '导入图像')
      setLocalPath('')
    } catch (failure) {
      if (scopeRef.current === `${projectId}:${id}`) setOpError(`导入失败：${messageOf(failure)}`)
    } finally {
      if (scopeRef.current === `${projectId}:${id}`) setBusyOp(null)
    }
  }

  async function handleExtract() {
    if (opDisabled || !projectId) return
    setBusyOp('extract')
    setOpError('')
    try {
      const receipt = await mediaGenAPI.extractVideoFrame({
        projectId,
        imageNodeId: id,
        extractMode,
        atMs: extractMode === FrameExtractMode.FrameExtractAtMs ? Math.max(0, Math.round(atMs)) : 0,
        format,
      })
      if (scopeRef.current !== `${projectId}:${id}`) return
      if (onSyncGraphReceipt) await onSyncGraphReceipt(receipt, '提取视频帧')
    } catch (failure) {
      if (scopeRef.current === `${projectId}:${id}`) setOpError(`抽帧失败：${messageOf(failure)}`)
    } finally {
      if (scopeRef.current === `${projectId}:${id}`) setBusyOp(null)
    }
  }

  return (
    <>
      <NodeResizeHandles nodeId={id} visible={selected && !node.collapsed} disabled={mutationsDisabled} />
      <article className={`canvas-node image-node${pathHighlighted ? ' is-path' : ''}${runningLocked ? ' is-running-locked' : ''}${node.locked ? ' is-content-locked' : ''}${node.stale ? ' is-stale' : ''}${node.collapsed ? ' is-collapsed' : ''}`}>
        <Handle
          id="image-input"
          type="target"
          position={Position.Left}
          isConnectable={!runningLocked}
          isConnectableStart={false}
          isConnectableEnd={!runningLocked}
          aria-label={`连接到 ${node.title}`}
          className="node-input-handle"
        />
        <header className="canvas-node-head" tabIndex={-1}>
          <span className="canvas-node-kind image-kind">图像</span>
          <strong title={node.title}>{node.title}</strong>
          <span className="canvas-node-status" role="status">{statusText}</span>
          {!node.collapsed ? <NodeSizeControl node={node} disabled={mutationsDisabled} onApply={data.onSetNodeLayout} /> : null}
          <NodeCollapseControl node={node} disabled={mutationsDisabled} onToggle={data.onSetNodeCollapsed} />
        </header>

        <div id={`node-content-${node.id}`} className="canvas-node-content image-node-content nowheel" hidden={Boolean(node.collapsed)}>
          {versions.length > 1 ? (
            <div className="multimodal-version-bar" role="group" aria-label="图像版本预览切换">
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

          {previewVersion ? (
            <div className="image-node-preview-wrap">
              {previewRead?.status === 'loading' ? <p className="canvas-node-hint" role="status">正在读取图像 v{previewVersion.n}…</p> : null}
              {previewRead?.status === 'error' ? (
                <div className="multimodal-inline-error" role="alert">
                  <span>读取失败：{previewRead.error}</span>
                  <button type="button" className="multimodal-mini-btn nodrag" onClick={() => loadVersion(previewVersion, true)}>重试</button>
                </div>
              ) : null}
              {previewRead?.status === 'ready' && !previewManifest ? (
                <div className="multimodal-inline-error" role="alert">
                  <span>图像清单格式无效，无法预览。</span>
                </div>
              ) : null}
              {previewManifest ? (
                <>
                  {mediaLoadError ? (
                    <div className="multimodal-inline-error" role="alert">
                      <span>{mediaLoadError}</span>
                      <button
                        type="button"
                        className="multimodal-mini-btn nodrag"
                        onClick={() => {
                          setMediaLoadError('')
                          setMediaReloadNonce((value) => value + 1)
                        }}
                      >
                        重试
                      </button>
                    </div>
                  ) : (
                    <img
                      key={`${id}:${previewVersion.n}:${previewVersion.artifactId}:${mediaReloadNonce}`}
                      className="image-node-preview"
                      loading="lazy"
                      src={buildNodeMediaUrl(projectId, id, previewVersion.n, previewVersion.artifactId, 'primary')}
                      alt={`${node.title} v${previewVersion.n}`}
                      onLoad={() => setMediaLoadError('')}
                      onError={() => setMediaLoadError('本地图像加载失败，请检查媒体产物完整性。')}
                    />
                  )}
                  <div className="multimodal-meta-row">
                    <span>{previewManifest.width} × {previewManifest.height}</span>
                    <span>{previewManifest.format.toUpperCase()} · {formatBytes(previewManifest.sizeBytes)}</span>
                    <span>
                      {previewManifest.sourceMode === 'extract_frame'
                        ? `抽帧 · v${previewManifest.sourceVideoVersion ?? 0} ${previewManifest.extractMode === 'at_ms' ? `${previewManifest.extractAtMs ?? 0}ms` : '尾帧'}`
                        : previewManifest.originalFilename ? `本地 · ${previewManifest.originalFilename}` : '本地导入'}
                    </span>
                  </div>
                </>
              ) : null}
            </div>
          ) : (
            <p className="canvas-node-hint">导入本地图片，或连接上游视频生成节点提取尾帧。</p>
          )}

          <div className="multimodal-section nodrag">
            <label className="multimodal-field-label" htmlFor={`image-path-${id}`}>本地图片导入</label>
            <div className="multimodal-inline-row">
              <input
                id={`image-path-${id}`}
                type="text"
                className="multimodal-input"
                value={localPath}
                disabled={opDisabled}
                placeholder="输入 PNG/JPG/WebP 路径"
                onChange={(event) => setLocalPath(event.currentTarget.value)}
              />
              {mediaGenAPI.pickLocalImageFile ? (
                <button type="button" className="multimodal-mini-btn" disabled={opDisabled} onClick={() => void handleBrowse()}>
                  浏览…
                </button>
              ) : null}
            </div>
            <button
              type="button"
              className="multimodal-action-btn"
              disabled={opDisabled || !localPath.trim()}
              onClick={() => void handleImport()}
            >
              {busyOp === 'import' ? '正在导入…' : '导入本地图像'}
            </button>
          </div>

          <div className="multimodal-section nodrag">
            <span className="multimodal-field-label">从上游视频抽帧</span>
            {videoInputEdges.length > 1 ? (
              <p className="canvas-node-hint multimodal-unbound-hint">
                已连接 {videoInputEdges.length} 个上游视频节点，请仅保留 1 条视频输入后再抽帧。
              </p>
            ) : videoInputEdge ? (
              <>
                <p className="canvas-node-hint">
                  上游：{videoInputEdge.sourceTitle}（{videoInputEdge.sourceVersion > 0 ? `已固定 v${videoInputEdge.sourceVersion}` : '未绑定版本'}）
                </p>
                {videoInputEdge.sourceVersion < 1 ? (
                  <p className="canvas-node-hint multimodal-unbound-hint">
                    {videoInputEdge.sourceOutputCount > 0
                      ? `当前连线未绑定版本（上游已有 v${videoInputEdge.sourceOutputCount}），请点击连线固定版本后再抽帧。`
                      : '上游视频节点尚未生成可用版本。'}
                  </p>
                ) : null}
                <div className="multimodal-inline-row">
                  <select
                    aria-label="抽帧模式"
                    className="multimodal-select"
                    value={extractMode}
                    disabled={opDisabled}
                    onChange={(event) => setExtractMode(event.currentTarget.value as FrameExtractMode)}
                  >
                    <option value={FrameExtractMode.FrameExtractLast}>尾帧 (last)</option>
                    <option value={FrameExtractMode.FrameExtractAtMs}>指定毫秒 (at_ms)</option>
                  </select>
                  {extractMode === FrameExtractMode.FrameExtractAtMs ? (
                    <input
                      type="number"
                      aria-label="抽帧毫秒"
                      className="multimodal-input multimodal-input-narrow"
                      min={0}
                      value={atMs}
                      disabled={opDisabled}
                      onChange={(event) => setAtMs(Number(event.currentTarget.value) || 0)}
                    />
                  ) : null}
                  <select
                    aria-label="抽帧格式"
                    className="multimodal-select multimodal-select-narrow"
                    value={format}
                    disabled={opDisabled}
                    onChange={(event) => setFormat(event.currentTarget.value as FrameImageFormat)}
                  >
                    <option value={FrameImageFormat.FrameFormatPNG}>PNG</option>
                    <option value={FrameImageFormat.FrameFormatJPEG}>JPG</option>
                    <option value={FrameImageFormat.FrameFormatWebP}>WebP</option>
                  </select>
                </div>
                <button
                  type="button"
                  className="multimodal-action-btn"
                  disabled={opDisabled || videoInputEdges.length !== 1 || videoInputEdge.sourceVersion < 1}
                  onClick={() => void handleExtract()}
                >
                  {busyOp === 'extract' ? '正在抽帧…' : '提取帧生成新版本'}
                </button>
              </>
            ) : (
              <p className="canvas-node-hint">连接上游视频生成节点后，可在此抽取尾帧或任意时间帧。</p>
            )}
          </div>

          {opError ? <p className="multimodal-inline-error" role="alert">{opError}</p> : null}
        </div>

        <Handle
          id="image-output"
          type="source"
          position={Position.Right}
          isConnectable={!runningLocked}
          isConnectableStart={!runningLocked}
          isConnectableEnd={false}
          aria-label={`${node.title} 输出端口`}
          className="node-output-handle"
        />
      </article>
    </>
  )
})
