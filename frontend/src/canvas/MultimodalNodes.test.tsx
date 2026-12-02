import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { ReactFlowProvider, type NodeProps } from '@xyflow/react'
import type { MediaTask, Node } from '../../bindings/audio-ui/internal/domain/entity'
import {
  AudioAlignMode,
  AudioOutputFormat,
  AudioSourceMode,
  EdgeRole,
  FrameExtractMode,
  FrameImageFormat,
  MediaTaskStatus,
  NodeType,
  OutputKind,
  TimingAlignSource,
  TimingGranularity,
  VideoAspectRatio,
  VideoResolution,
} from '../../bindings/audio-ui/internal/domain/valueobject'
import { FALLBACK_EDGE_TTS_VOICES, type MediaAPI } from '../api/media'
import { FALLBACK_SEEDANCE_MODELS, type MediaGenAPI } from '../api/mediagen'
import { useMediaTaskStore } from '../stores/mediaTaskStore'
import { MediaCredentialPanel } from '../ui/MediaCredentialPanel'
import { AudioNode } from './AudioNode'
import { ImageNode } from './ImageNode'
import { VideoGenNode } from './VideoGenNode'
import type { CanvasFlowNode, CanvasFlowNodeType, CanvasNodeData } from './flowModel'
import type { GraphAPI } from './graphApi'

function renderInFlow(ui: ReactNode) {
  return render(<ReactFlowProvider>{ui}</ReactFlowProvider>)
}

function makeNode(id: string, type: NodeType, overrides: Partial<Node> = {}): Node {
  return {
    id,
    type,
    title: id,
    parent: '',
    position: { x: 0, y: 0 },
    size: { width: 320, height: 240 },
    params: {},
    rounds: [],
    locked: false,
    stale: false,
    ...overrides,
  }
}

function makeGraphAPI(): GraphAPI {
  return {
    addNode: vi.fn(),
    connect: vi.fn(),
    disconnect: vi.fn(),
    reconnectTarget: vi.fn(),
    moveNode: vi.fn(),
    setNodeLayout: vi.fn(),
    setNodeCollapsed: vi.fn(),
    setEdgeScriptVersion: vi.fn(),
    setEdgeSourceVersion: vi.fn(),
    selectNode: vi.fn(),
    updateNodeParams: vi.fn().mockResolvedValue({ projectId: 'p_test', projectRevision: 2, nodeId: 'n_video_gen' }),
    getTopicCandidates: vi.fn(),
    getScriptVersion: vi.fn(),
    getNodeAssetVersion: vi.fn().mockImplementation(async (nodeId: string, version: number) => {
      if (nodeId === 'n_image') {
        return {
          nodeId,
          nodeType: NodeType.NodeTypeImage,
          version: { n: version, artifactId: `sha256:art-${version}`, runId: `r_${version}` },
          kind: OutputKind.OutputKindImageAsset,
          payload: JSON.stringify({
            mediaArtifactId: `sha256:raw-img-${version}`,
            sourceMode: 'local_import',
            format: 'png',
            mimeType: 'image/png',
            width: 1280,
            height: 720,
            sizeBytes: 4096,
          }),
        }
      }
      if (nodeId === 'n_audio') {
        return {
          nodeId,
          nodeType: NodeType.NodeTypeAudio,
          version: { n: version, artifactId: `sha256:aud-art-${version}`, taskId: `mt_${version}` },
          kind: OutputKind.OutputKindAudioBundle,
          payload: JSON.stringify({
            mediaArtifactId: `sha256:raw-aud-${version}`,
            timingArtifactId: `sha256:timing-${version}`,
            srtArtifactId: `sha256:srt-${version}`,
            sourceMode: version === 1 ? 'local_import' : 'tts',
            format: 'mp3',
            mimeType: 'audio/mpeg',
            durationMs: 4200,
            sizeBytes: 65536,
          }),
        }
      }
      return {
        nodeId,
        nodeType: NodeType.NodeTypeVideoGen,
        version: { n: version, artifactId: `sha256:art-${version}`, runId: `r_${version}` },
        kind: OutputKind.OutputKindVideoAsset,
        payload: JSON.stringify({
          mediaArtifactId: `sha256:raw-vid-${version}`,
          model: 'doubao-seedance-1-5-pro-251215',
          resolution: '720p',
          aspectRatio: 'adaptive',
          requestedDurationSec: 5,
          firstFrameThumbArtifactId: `sha256:thumb-${version}`,
          stream: {
            durationMs: 5000,
            video: { width: 1280, height: 720 },
          },
        }),
      }
    }),
  }
}

function makeMediaGenAPI(): MediaGenAPI {
  return {
    listVideoModels: vi.fn().mockResolvedValue(FALLBACK_SEEDANCE_MODELS),
    getProviderCredentialStatus: vi.fn().mockResolvedValue({
      provider: 'seedance',
      configured: false,
    }),
    setProviderAPIKey: vi.fn().mockResolvedValue({
      provider: 'seedance',
      configured: true,
      maskedHint: 'ark-****99',
    }),
    deleteProviderAPIKey: vi.fn().mockResolvedValue(undefined),
    previewVideoGen: vi.fn().mockResolvedValue({
      nodeId: 'n_video_gen',
      provider: 'seedance',
      model: 'doubao-seedance-1-5-pro-251215',
      modelDisplayName: 'Seedance 1.5 Pro',
      credentialConfigured: true,
      prompt: '航拍雨夜',
      resolution: VideoResolution.VideoResolution720p,
      aspectRatio: VideoAspectRatio.VideoRatioAdaptive,
      durationSec: 5,
      generateAudio: false,
      watermark: false,
      slots: [
        {
          edgeId: 'e_ff',
          sourceNodeId: 'n_image',
          sourceType: NodeType.NodeTypeImage,
          edgeRole: EdgeRole.EdgeRoleFirstFrame,
          sourceVersion: 1,
          summary: '首帧图 v1',
        },
      ],
      capabilities: FALLBACK_SEEDANCE_MODELS[0]!.capabilities,
    }),
    startVideoGen: vi.fn().mockResolvedValue({
      id: 'mt_1',
      projectId: 'p_test',
      nodeId: 'n_video_gen',
      provider: 'seedance',
      model: 'doubao-seedance-1-5-pro-251215',
      status: MediaTaskStatus.MediaTaskQueued,
      createdAt: '2026-11-30T08:00:00Z',
      updatedAt: '2026-11-30T08:00:00Z',
    } as MediaTask),
    cancelVideoTask: vi.fn().mockResolvedValue({
      id: 'mt_1',
      projectId: 'p_test',
      nodeId: 'n_video_gen',
      provider: 'seedance',
      model: 'doubao-seedance-1-5-pro-251215',
      status: MediaTaskStatus.MediaTaskCanceled,
      createdAt: '2026-11-30T08:00:00Z',
      updatedAt: '2026-11-30T08:00:05Z',
    } as MediaTask),
    listMediaTasks: vi.fn().mockResolvedValue([]),
    getMediaTask: vi.fn(),
    importLocalImage: vi.fn().mockResolvedValue({ projectId: 'p_test', projectRevision: 3, nodeId: 'n_image' }),
    extractVideoFrame: vi.fn().mockResolvedValue({ projectId: 'p_test', projectRevision: 4, nodeId: 'n_image' }),
    chainTailFrameToVideoGen: vi.fn().mockResolvedValue({
      project: {
        id: 'p_test',
        name: '测试',
        revision: 5,
        activeNodeId: 'n_next_video',
        schemaVersion: 6,
        createdAt: '',
        updatedAt: '',
      },
      imageNode: makeNode('n_tail_img', NodeType.NodeTypeImage),
      nextVideoNode: makeNode('n_next_video', NodeType.NodeTypeVideoGen),
    }),
    pickLocalImageFile: vi.fn().mockResolvedValue('D:\\assets\\cover.png'),
  }
}

function makeBaseData(
  node: Node,
  graphApi: GraphAPI,
  mediaGenAPI: MediaGenAPI,
  overrides: Partial<CanvasNodeData> = {},
): CanvasNodeData {
  return {
    node,
    projectId: 'p_test',
    runningLocked: false,
    pathHighlighted: false,
    hasInputs: false,
    topicCandidates: [],
    candidates: [],
    mutationsDisabled: false,
    incomingSlotEdges: [],
    mediaGenAPI,
    onGetNodeAssetVersion: graphApi.getNodeAssetVersion,
    onUpdateNodeParams: vi.fn().mockResolvedValue(true),
    onSyncGraphReceipt: vi.fn().mockResolvedValue(true),
    onAddChild: vi.fn(),
    ...overrides,
  }
}

function makeFlowNodeProps(type: CanvasFlowNodeType, node: Node, data: CanvasNodeData): NodeProps<CanvasFlowNode> {
  return {
    id: node.id,
    type,
    data,
    selected: false,
    dragging: false,
    zIndex: 0,
    selectable: true,
    deletable: false,
    draggable: true,
    isConnectable: true,
    positionAbsoluteX: 0,
    positionAbsoluteY: 0,
  }
}

describe('ImageNode', () => {
  beforeEach(() => {
    useMediaTaskStore.getState().clear()
  })

  it('browses and imports local image, switches asset versions, and extracts upstream video frame', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const onSyncGraphReceipt = vi.fn().mockResolvedValue(true)
    const imageNode = makeNode('n_image', NodeType.NodeTypeImage, {
      title: '分镜图像',
      assetVersions: [
        { n: 1, artifactId: 'sha256:art-1', runId: 'r_1' },
        { n: 2, artifactId: 'sha256:art-2', runId: 'r_2' },
      ],
    })

    const data = makeBaseData(imageNode, graphApi, mediaGenAPI, {
      hasInputs: true,
      incomingSlotEdges: [
        {
          edgeId: 'e_vid_img',
          sourceNodeId: 'n_upstream_video',
          sourceTitle: '上一段视频',
          sourceType: NodeType.NodeTypeVideoGen,
          edgeRole: EdgeRole.EdgeRoleDefault,
          sourceVersion: 1,
          sourceOutputCount: 1,
        },
      ],
      onSyncGraphReceipt,
    })

    renderInFlow(<ImageNode {...makeFlowNodeProps(NodeType.NodeTypeImage, imageNode, data)} />)

    const previewImg = await screen.findByRole('img', { name: '分镜图像 v2' })
    expect(previewImg).toHaveAttribute('src', '/__audioui__/media?projectId=p_test&nodeId=n_image&version=2&asset=primary&v=sha256%3Aart-2')

    fireEvent.click(screen.getByRole('button', { name: 'v1' }))
    await waitFor(() => expect(screen.getByRole('img', { name: '分镜图像 v1' })).toHaveAttribute(
      'src',
      '/__audioui__/media?projectId=p_test&nodeId=n_image&version=1&asset=primary&v=sha256%3Aart-1',
    ))

    fireEvent.click(screen.getByRole('button', { name: '浏览…' }))
    await waitFor(() => expect(screen.getByDisplayValue('D:\\assets\\cover.png')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '导入本地图像' }))
    await waitFor(() => expect(mediaGenAPI.importLocalImage).toHaveBeenCalledWith({
      projectId: 'p_test',
      nodeId: 'n_image',
      sourcePath: 'D:\\assets\\cover.png',
    }))
    expect(onSyncGraphReceipt).toHaveBeenCalledWith(
      { projectId: 'p_test', projectRevision: 3, nodeId: 'n_image' },
      '导入图像',
    )

    fireEvent.change(screen.getByLabelText('抽帧模式'), { target: { value: FrameExtractMode.FrameExtractAtMs } })
    fireEvent.change(screen.getByLabelText('抽帧毫秒'), { target: { value: '1250' } })
    fireEvent.change(screen.getByLabelText('抽帧格式'), { target: { value: FrameImageFormat.FrameFormatWebP } })
    fireEvent.click(screen.getByRole('button', { name: '提取帧生成新版本' }))
    await waitFor(() => expect(mediaGenAPI.extractVideoFrame).toHaveBeenCalledWith({
      projectId: 'p_test',
      imageNodeId: 'n_image',
      extractMode: FrameExtractMode.FrameExtractAtMs,
      atMs: 1250,
      format: FrameImageFormat.FrameFormatWebP,
    }))
    expect(onSyncGraphReceipt).toHaveBeenCalledWith(
      { projectId: 'p_test', projectRevision: 4, nodeId: 'n_image' },
      '提取视频帧',
    )
  })

  it('shows binding guidance when upstream video edge has unbound sourceVersion', () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const imageNode = makeNode('n_image', NodeType.NodeTypeImage, { title: '分镜图像' })
    const data = makeBaseData(imageNode, graphApi, mediaGenAPI, {
      hasInputs: true,
      incomingSlotEdges: [
        {
          edgeId: 'e_vid_img_unbound',
          sourceNodeId: 'n_upstream_video',
          sourceTitle: '上一段视频',
          sourceType: NodeType.NodeTypeVideoGen,
          edgeRole: EdgeRole.EdgeRoleDefault,
          sourceVersion: 0,
          sourceOutputCount: 2,
        },
      ],
    })

    renderInFlow(<ImageNode {...makeFlowNodeProps(NodeType.NodeTypeImage, imageNode, data)} />)
    expect(screen.getByText('当前连线未绑定版本（上游已有 v2），请点击连线固定版本后再抽帧。')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '提取帧生成新版本' })).toBeDisabled()
  })
})

describe('VideoGenNode', () => {
  afterEach(() => {
    useMediaTaskStore.getState().clear()
  })

  it('supports Seedance parameters, preview gate with inline API key, task execution/cancel, and version/tail-frame actions', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const onSyncGraphReceipt = vi.fn().mockResolvedValue(true)
    const videoNode = makeNode('n_video_gen', NodeType.NodeTypeVideoGen, {
      title: '夜景分镜',
      params: {
        instruction: '航拍雨夜',
        videoGen: {
          model: 'doubao-seedance-1-5-pro-251215',
          resolution: VideoResolution.VideoResolution720p,
          aspectRatio: VideoAspectRatio.VideoRatioAdaptive,
          durationSec: 5,
        },
      },
      assetVersions: [
        { n: 1, artifactId: 'sha256:art-1', runId: 'r_v1' },
        { n: 2, artifactId: 'sha256:art-2', runId: 'r_v2' },
      ],
    })

    vi.mocked(mediaGenAPI.previewVideoGen)
      .mockResolvedValueOnce({
        nodeId: 'n_video_gen',
        provider: 'seedance',
        model: 'doubao-seedance-1-5-pro-251215',
        modelDisplayName: 'Seedance 1.5 Pro',
        credentialConfigured: false,
        prompt: '航拍雨夜',
        resolution: VideoResolution.VideoResolution720p,
        aspectRatio: VideoAspectRatio.VideoRatioAdaptive,
        durationSec: 5,
        generateAudio: false,
        watermark: false,
        slots: [
          {
            edgeId: 'e_ff',
            sourceNodeId: 'n_image',
            sourceType: NodeType.NodeTypeImage,
            edgeRole: EdgeRole.EdgeRoleFirstFrame,
            sourceVersion: 1,
            summary: '首帧图 v1',
          },
        ],
        capabilities: FALLBACK_SEEDANCE_MODELS[0]!.capabilities,
      })
      .mockResolvedValueOnce({
        nodeId: 'n_video_gen',
        provider: 'seedance',
        model: 'doubao-seedance-1-5-pro-251215',
        modelDisplayName: 'Seedance 1.5 Pro',
        credentialConfigured: true,
        prompt: '航拍雨夜',
        resolution: VideoResolution.VideoResolution720p,
        aspectRatio: VideoAspectRatio.VideoRatioAdaptive,
        durationSec: 5,
        generateAudio: false,
        watermark: false,
        slots: [
          {
            edgeId: 'e_ff',
            sourceNodeId: 'n_image',
            sourceType: NodeType.NodeTypeImage,
            edgeRole: EdgeRole.EdgeRoleFirstFrame,
            sourceVersion: 1,
            summary: '首帧图 v1',
          },
        ],
        capabilities: FALLBACK_SEEDANCE_MODELS[0]!.capabilities,
      })

    const data = makeBaseData(videoNode, graphApi, mediaGenAPI, {
      hasInputs: true,
      incomingSlotEdges: [
        {
          edgeId: 'e_ff',
          sourceNodeId: 'n_image',
          sourceTitle: '首帧图',
          sourceType: NodeType.NodeTypeImage,
          edgeRole: EdgeRole.EdgeRoleFirstFrame,
          sourceVersion: 1,
          sourceOutputCount: 1,
        },
      ],
      onSyncGraphReceipt,
    })

    const { container } = renderInFlow(<VideoGenNode {...makeFlowNodeProps(NodeType.NodeTypeVideoGen, videoNode, data)} />)

    const ratioSelect = screen.getByLabelText('视频宽高比') as HTMLSelectElement
    expect(ratioSelect).toBeDisabled()
    expect(ratioSelect.value).toBe(VideoAspectRatio.VideoRatioAdaptive)

    await waitFor(() => expect(container.querySelector('video.video-gen-player')).toHaveAttribute(
      'src',
      '/__audioui__/media?projectId=p_test&nodeId=n_video_gen&version=2&asset=primary&v=sha256%3Aart-2',
    ))

    fireEvent.click(screen.getByRole('button', { name: '重新抽卡生成新版本' }))
    expect(await screen.findByRole('dialog', { name: '确认提交视频生成参数' })).toBeInTheDocument()
    const confirmStart = screen.getByRole('button', { name: '确认并提交生成' })
    expect(confirmStart).toBeDisabled()

    fireEvent.change(screen.getByLabelText('输入 Seedance API Key'), { target: { value: 'ark-secret-1234' } })
    fireEvent.click(screen.getByRole('button', { name: '保存密钥' }))
    await waitFor(() => expect(mediaGenAPI.setProviderAPIKey).toHaveBeenCalledWith({
      provider: 'seedance',
      apiKey: 'ark-secret-1234',
    }))
    await waitFor(() => expect(confirmStart).not.toBeDisabled())

    fireEvent.click(confirmStart)
    await waitFor(() => expect(mediaGenAPI.startVideoGen).toHaveBeenCalledWith({
      projectId: 'p_test',
      nodeId: 'n_video_gen',
    }))
    await waitFor(() => expect(screen.getAllByText('远端排队中').length).toBeGreaterThanOrEqual(1))

    fireEvent.click(screen.getByRole('button', { name: '取消生成' }))
    await waitFor(() => expect(mediaGenAPI.cancelVideoTask).toHaveBeenCalledWith('mt_1', 'p_test'))

    fireEvent.click(screen.getByRole('button', { name: 'v1' }))
    await waitFor(() => expect(container.querySelector('video.video-gen-player')).toHaveAttribute(
      'src',
      '/__audioui__/media?projectId=p_test&nodeId=n_video_gen&version=1&asset=primary&v=sha256%3Aart-1',
    ))
    expect(graphApi.setEdgeSourceVersion).not.toHaveBeenCalled()
    expect(graphApi.setEdgeScriptVersion).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '提取尾帧接续下一镜' }))
    await waitFor(() => expect(mediaGenAPI.chainTailFrameToVideoGen).toHaveBeenCalledWith({
      projectId: 'p_test',
      videoNodeId: 'n_video_gen',
      sourceVideoVersion: 1,
      extractMode: FrameExtractMode.FrameExtractLast,
      atMs: 0,
      format: FrameImageFormat.FrameFormatPNG,
      createNextVideoGen: true,
    }))
    expect(onSyncGraphReceipt).toHaveBeenCalledWith(
      { projectId: 'p_test', projectRevision: 5, nodeId: 'n_next_video' },
      '提取尾帧接续',
      'n_next_video',
    )
  })

  it('blocks start when PreviewVideoGen fails', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    vi.mocked(mediaGenAPI.previewVideoGen).mockRejectedValueOnce(new Error('缺少提示词或首帧'))
    const videoNode = makeNode('n_video_gen', NodeType.NodeTypeVideoGen, {
      title: '空参数视频',
      params: {
        videoGen: {
          model: 'doubao-seedance-1-5-pro-251215',
          ratio: VideoAspectRatio.VideoRatio16x9,
        } as Node['params']['videoGen'],
      },
    })

    const data = makeBaseData(videoNode, graphApi, mediaGenAPI)
    renderInFlow(<VideoGenNode {...makeFlowNodeProps(NodeType.NodeTypeVideoGen, videoNode, data)} />)

    fireEvent.click(screen.getByRole('button', { name: '预览参数并生成视频' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('缺少提示词或首帧')
    expect(mediaGenAPI.startVideoGen).not.toHaveBeenCalled()
  })

  it('persists adaptive aspectRatio before preview when first_frame is newly connected', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const onUpdateNodeParams = vi.fn().mockResolvedValue(true)
    const videoNode = makeNode('n_video_gen', NodeType.NodeTypeVideoGen, {
      title: '后连首帧',
      params: {
        instruction: '镜头推进',
        videoGen: {
          model: 'doubao-seedance-1-5-pro-251215',
          resolution: VideoResolution.VideoResolution720p,
          aspectRatio: VideoAspectRatio.VideoRatio16x9,
          durationSec: 5,
        },
      },
    })

    const data = makeBaseData(videoNode, graphApi, mediaGenAPI, {
      hasInputs: true,
      onUpdateNodeParams,
      incomingSlotEdges: [
        {
          edgeId: 'e_ff',
          sourceNodeId: 'n_image',
          sourceTitle: '首帧图',
          sourceType: NodeType.NodeTypeImage,
          edgeRole: EdgeRole.EdgeRoleFirstFrame,
          sourceVersion: 1,
          sourceOutputCount: 1,
        },
      ],
    })

    renderInFlow(<VideoGenNode {...makeFlowNodeProps(NodeType.NodeTypeVideoGen, videoNode, data)} />)
    fireEvent.click(screen.getByRole('button', { name: '预览参数并生成视频' }))

    await waitFor(() => expect(mediaGenAPI.previewVideoGen).toHaveBeenCalledTimes(1))
    expect(onUpdateNodeParams).toHaveBeenCalledWith(
      'n_video_gen',
      '后连首帧',
      expect.objectContaining({
        videoGen: expect.objectContaining({
          aspectRatio: VideoAspectRatio.VideoRatioAdaptive,
        }),
      }),
      'p_test',
    )
  })

  it('reverts adaptive aspectRatio to 16:9 when image slots are disconnected and restores focus on Escape', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const onUpdateNodeParams = vi.fn().mockResolvedValue(true)
    const videoNode = makeNode('n_video_gen', NodeType.NodeTypeVideoGen, {
      title: '断开首帧转纯文生',
      params: {
        instruction: '城市航拍',
        videoGen: {
          model: 'doubao-seedance-1-5-pro-251215',
          resolution: VideoResolution.VideoResolution720p,
          aspectRatio: VideoAspectRatio.VideoRatioAdaptive,
          durationSec: 5,
        },
      },
    })

    const data = makeBaseData(videoNode, graphApi, mediaGenAPI, {
      hasInputs: false,
      onUpdateNodeParams,
      incomingSlotEdges: [],
    })

    renderInFlow(<VideoGenNode {...makeFlowNodeProps(NodeType.NodeTypeVideoGen, videoNode, data)} />)
    const ratioSelect = screen.getByLabelText('视频宽高比') as HTMLSelectElement
    expect(ratioSelect.value).toBe(VideoAspectRatio.VideoRatio16x9)

    const trigger = screen.getByRole('button', { name: '预览参数并生成视频' })
    fireEvent.click(trigger)

    const dialog = await screen.findByRole('dialog', { name: '确认提交视频生成参数' })
    expect(onUpdateNodeParams).toHaveBeenCalledWith(
      'n_video_gen',
      '断开首帧转纯文生',
      expect.objectContaining({
        videoGen: expect.objectContaining({
          aspectRatio: VideoAspectRatio.VideoRatio16x9,
        }),
      }),
      'p_test',
    )

    fireEvent.keyDown(dialog, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '确认提交视频生成参数' })).not.toBeInTheDocument())
    await waitFor(() => expect(document.activeElement).toBe(trigger))
  })
})

describe('MediaCredentialPanel', () => {
  it('displays credential status and saves or clears the Ark API Key', async () => {
    const mediaGenAPI = makeMediaGenAPI()
    vi.mocked(mediaGenAPI.getProviderCredentialStatus).mockResolvedValueOnce({
      provider: 'seedance',
      configured: true,
      maskedHint: 'ark-****12',
    })
    render(<MediaCredentialPanel api={mediaGenAPI} />)

    expect(await screen.findByText('已配置 · ark-****12')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('火山方舟 Seedance API Key'), { target: { value: 'ark-new-99' } })
    fireEvent.click(screen.getByRole('button', { name: '保存密钥' }))
    await waitFor(() => expect(mediaGenAPI.setProviderAPIKey).toHaveBeenCalledWith({
      provider: 'seedance',
      apiKey: 'ark-new-99',
    }))

    fireEvent.click(screen.getByRole('button', { name: '清除密钥' }))
    await waitFor(() => expect(mediaGenAPI.deleteProviderAPIKey).toHaveBeenCalledWith('seedance'))
    expect(await screen.findByText('未配置')).toBeInTheDocument()
  })

  it('switches to OpenAI TTS and ASR tabs to manage audio DPAPI credentials', async () => {
    const mediaGenAPI = makeMediaGenAPI()
    vi.mocked(mediaGenAPI.getProviderCredentialStatus).mockImplementation(async (provider) => ({
      provider,
      configured: provider === 'openai_asr',
      maskedHint: provider === 'openai_asr' ? 'sk-****88' : '',
    }))
    vi.mocked(mediaGenAPI.setProviderAPIKey).mockImplementation(async (req) => ({
      provider: req.provider,
      configured: true,
      maskedHint: 'sk-****11',
    }))

    render(<MediaCredentialPanel api={mediaGenAPI} />)
    await screen.findByText('未配置')

    fireEvent.click(screen.getByRole('tab', { name: 'OpenAI TTS' }))
    const ttsInput = await screen.findByLabelText('OpenAI 兼容 TTS API Key')
    fireEvent.change(ttsInput, { target: { value: 'sk-tts-secret-11' } })
    fireEvent.click(screen.getByRole('button', { name: '保存密钥' }))
    await waitFor(() => expect(mediaGenAPI.setProviderAPIKey).toHaveBeenCalledWith({
      provider: 'openai_tts',
      apiKey: 'sk-tts-secret-11',
    }))

    fireEvent.click(screen.getByRole('tab', { name: 'OpenAI ASR' }))
    expect(await screen.findByText('已配置 · sk-****88')).toBeInTheDocument()
  })
})

function makeMediaAPI(): MediaAPI {
  return {
    listEdgeTTSVoices: vi.fn().mockResolvedValue(FALLBACK_EDGE_TTS_VOICES),
    previewAudioSynthesis: vi.fn().mockResolvedValue({
      nodeId: 'n_audio',
      provider: 'openai_tts',
      model: 'tts-1',
      voice: 'alloy',
      speed: 1,
      pitchHz: 0,
      volumePct: 0,
      format: AudioOutputFormat.AudioFormatMP3,
      language: 'zh-CN',
      text: '欢迎来到音游解析',
      runeCount: 8,
      requiresCredential: true,
      credentialConfigured: false,
      slots: [],
    }),
    synthesizeAudio: vi.fn().mockResolvedValue({ projectId: 'p_test', projectRevision: 6, nodeId: 'n_audio' }),
    importLocalAudio: vi.fn().mockResolvedValue({ projectId: 'p_test', projectRevision: 7, nodeId: 'n_audio' }),
    realignAudio: vi.fn().mockResolvedValue({ projectId: 'p_test', projectRevision: 8, nodeId: 'n_audio' }),
    getNodeTiming: vi.fn().mockImplementation(async ({ version }) => ({
      schemaVersion: 1,
      kind: OutputKind.OutputKindTiming,
      audioArtifactId: `sha256:raw-aud-${version}`,
      durationMs: 4200,
      granularity: TimingGranularity.TimingGranularityWord,
      alignSource: version === 2 ? TimingAlignSource.TimingAlignWhisperCLI : TimingAlignSource.TimingAlignSilenceSplit,
      language: 'zh-CN',
      segments: [
        {
          index: 0,
          text: '第一句字幕',
          startMs: 200,
          endMs: 1800,
          words: [
            { text: '第一句', startMs: 200, endMs: 900 },
            { text: '字幕', startMs: 900, endMs: 1800 },
          ],
        },
        {
          index: 1,
          text: '第二句卡点',
          startMs: 2100,
          endMs: 4000,
          words: [
            { text: '第二句', startMs: 2100, endMs: 3000 },
            { text: '卡点', startMs: 3000, endMs: 4000 },
          ],
        },
      ],
      beats: [
        { atMs: 500, strength: 0.9 },
        { atMs: 1500, strength: 0.8 },
        { atMs: 2500, strength: 0.95 },
      ],
      createdAt: '2026-12-02T00:00:00Z',
    })),
    pickLocalAudioFile: vi.fn().mockResolvedValue('D:\\audio\\bgm.wav'),
    pickLocalSubtitleFile: vi.fn().mockResolvedValue('D:\\audio\\bgm.srt'),
  }
}

describe('AudioNode', () => {
  it('renders audio player, word timeline, beats, seeks on cue click, and supports TTS confirm + local import + realign', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const mediaAPI = makeMediaAPI()
    const onSyncGraphReceipt = vi.fn().mockResolvedValue(true)

    const audioNode = makeNode('n_audio', NodeType.NodeTypeAudio, {
      title: '开场旁白',
      assetVersions: [
        { n: 1, artifactId: 'sha256:aud-art-1', taskId: 'mt_1' },
        { n: 2, artifactId: 'sha256:aud-art-2', taskId: 'mt_2' },
      ],
      params: {
        instruction: '欢迎来到音游解析',
        audio: {
          mode: AudioSourceMode.AudioSourceTTS,
          provider: 'openai_tts',
          model: 'tts-1',
          voice: 'alloy',
          speed: 1,
          format: AudioOutputFormat.AudioFormatMP3,
          alignMode: AudioAlignMode.AudioAlignAuto,
          extractBeat: true,
        },
      },
    })

    const data = makeBaseData(audioNode, graphApi, mediaGenAPI, {
      mediaAPI,
      onSyncGraphReceipt,
    })

    const { container } = renderInFlow(<AudioNode {...makeFlowNodeProps(NodeType.NodeTypeAudio, audioNode, data)} />)

    // Loads v2 audio stream, word-level timeline, beats, and SRT download link.
    const audioEl = await waitFor(() => {
      const el = container.querySelector('audio') as HTMLAudioElement | null
      expect(el).not.toBeNull()
      return el!
    })
    expect(audioEl).toHaveAttribute(
      'src',
      '/__audioui__/media?projectId=p_test&nodeId=n_audio&version=2&asset=primary&v=sha256%3Aaud-art-2',
    )
    expect(await screen.findByText('第二句卡点')).toBeInTheDocument()
    expect(screen.getByText('节拍 ×3')).toBeInTheDocument()
    expect(screen.getByText('本地 Whisper CLI · 词级')).toBeInTheDocument()

    // Clicking second cue seeks <audio> currentTime to 2.1s.
    fireEvent.click(screen.getByRole('button', { name: /第二句卡点/ }))
    expect(audioEl.currentTime).toBeCloseTo(2.1, 2)

    // TTS preview dialog -> inline DPAPI save for openai_tts -> confirm synthesis.
    fireEvent.click(screen.getByRole('button', { name: '预览并生成配音' }))
    const dialog = await screen.findByRole('dialog', { name: '确认合成配音参数' })
    const confirmBtn = screen.getByRole('button', { name: '确认合成配音' })
    expect(confirmBtn).toBeDisabled()
    fireEvent.change(screen.getByLabelText('弹窗内输入 OpenAI TTS API Key'), { target: { value: 'sk-tts-inline-99' } })
    fireEvent.click(dialog.querySelector('button.multimodal-mini-btn')!)
    await waitFor(() => expect(mediaGenAPI.setProviderAPIKey).toHaveBeenCalledWith({
      provider: 'openai_tts',
      apiKey: 'sk-tts-inline-99',
    }))
    await waitFor(() => expect(confirmBtn).not.toBeDisabled())
    fireEvent.click(confirmBtn)
    await waitFor(() => expect(mediaAPI.synthesizeAudio).toHaveBeenCalledWith({ projectId: 'p_test', nodeId: 'n_audio' }))
    await waitFor(() => expect(onSyncGraphReceipt).toHaveBeenCalledWith(
      { projectId: 'p_test', projectRevision: 6, nodeId: 'n_audio' },
      '生成配音',
    ))

    // Switch to Local Import mode -> browse audio & SRT -> import -> realign v2.
    fireEvent.click(screen.getByRole('button', { name: '本地导入' }))
    fireEvent.change(screen.getByLabelText('本地音频路径'), { target: { value: 'D:\\audio\\bgm.wav' } })
    fireEvent.change(screen.getByLabelText('本地 SRT 字幕路径'), { target: { value: 'D:\\audio\\bgm.srt' } })
    fireEvent.click(screen.getByRole('button', { name: '导入并对齐音频' }))
    await waitFor(() => expect(mediaAPI.importLocalAudio).toHaveBeenCalledWith({
      projectId: 'p_test',
      nodeId: 'n_audio',
      sourcePath: 'D:\\audio\\bgm.wav',
      subtitlePath: 'D:\\audio\\bgm.srt',
    }))

    fireEvent.click(screen.getByRole('button', { name: '重新对齐 v2 → 新版本' }))
    await waitFor(() => expect(mediaAPI.realignAudio).toHaveBeenCalledWith({
      projectId: 'p_test',
      nodeId: 'n_audio',
      sourceVersion: 2,
    }))
  })

  it('resets pitchHz and volumePct to zero when switching from edge_tts to openai_tts', async () => {
    const graphApi = makeGraphAPI()
    const mediaGenAPI = makeMediaGenAPI()
    const mediaAPI = makeMediaAPI()
    const onUpdateNodeParams = vi.fn().mockResolvedValue(true)

    const audioNode = makeNode('n_audio_switch', NodeType.NodeTypeAudio, {
      title: '切换引擎测试',
      params: {
        instruction: '测试音色与音调重置',
        audio: {
          mode: AudioSourceMode.AudioSourceTTS,
          provider: 'edge_tts',
          model: 'edge-neural',
          voice: 'zh-CN-XiaoxiaoNeural',
          speed: 1,
          pitchHz: 12,
          volumePct: -15,
          format: AudioOutputFormat.AudioFormatMP3,
          alignMode: AudioAlignMode.AudioAlignAuto,
        },
      },
    })

    const data = makeBaseData(audioNode, graphApi, mediaGenAPI, {
      mediaAPI,
      onUpdateNodeParams,
    })

    renderInFlow(<AudioNode {...makeFlowNodeProps(NodeType.NodeTypeAudio, audioNode, data)} />)

    expect(screen.getByLabelText('音调')).toHaveValue(12)
    expect(screen.getByLabelText('音量')).toHaveValue(-15)

    fireEvent.change(screen.getByLabelText('语音引擎'), { target: { value: 'openai_tts' } })

    expect(screen.getByLabelText('音调')).toHaveValue(0)
    expect(screen.getByLabelText('音量')).toHaveValue(0)
    expect(screen.getByLabelText('时间戳对齐策略')).toBeInTheDocument()

    await waitFor(() => expect(onUpdateNodeParams).toHaveBeenCalledWith(
      'n_audio_switch',
      '切换引擎测试',
      expect.objectContaining({
        audio: expect.objectContaining({
          provider: 'openai_tts',
          pitchHz: 0,
          volumePct: 0,
        }),
      }),
      'p_test',
    ))
  })
})
