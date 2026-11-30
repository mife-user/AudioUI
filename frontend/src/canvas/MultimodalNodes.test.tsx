import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { ReactFlowProvider, type NodeProps } from '@xyflow/react'
import type { MediaTask, Node } from '../../bindings/audio-ui/internal/domain/entity'
import {
  EdgeRole,
  FrameExtractMode,
  FrameImageFormat,
  MediaTaskStatus,
  NodeType,
  OutputKind,
  VideoAspectRatio,
  VideoResolution,
} from '../../bindings/audio-ui/internal/domain/valueobject'
import { FALLBACK_SEEDANCE_MODELS, type MediaGenAPI } from '../api/mediagen'
import { useMediaTaskStore } from '../stores/mediaTaskStore'
import { MediaCredentialPanel } from '../ui/MediaCredentialPanel'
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
})
