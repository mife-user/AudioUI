import { Dialogs, Events } from '@wailsio/runtime'
import { MediaGenService } from '../../bindings/audio-ui/internal/handler'
import type {
  ChainTailFrameRequest,
  ExtractVideoFrameRequest,
  ImportLocalImageRequest,
  PreviewVideoGenRequest,
  SetProviderAPIKeyRequest,
  StartVideoGenRequest,
} from '../../bindings/audio-ui/internal/handler'
import type {
  ChainTailFrameResult,
  GraphMutationReceipt,
  MediaTask,
  MediaTaskSummary,
  VideoGenPreview,
} from '../../bindings/audio-ui/internal/domain/entity'
import {
  MediaTaskStatus,
  VideoAspectRatio,
  VideoResolution,
  type ProviderCredentialStatus,
  type SeedanceModelSpec,
} from '../../bindings/audio-ui/internal/domain/valueobject'
import { eventData, isRecord } from './events'

export type MediaTaskEvent = {
  projectId: string
  taskId: string
  nodeId: string
  status: MediaTaskStatus
  providerTaskId?: string
  assetVersion?: number
  errorCode?: string
  error?: string
  updatedAt: string
}

export type NodeMediaAssetKind = 'primary' | 'first_thumb' | 'last_thumb' | 'srt'

export type MediaGenAPI = {
  listVideoModels: () => Promise<SeedanceModelSpec[]>
  getProviderCredentialStatus: (provider: string) => Promise<ProviderCredentialStatus>
  setProviderAPIKey: (request: SetProviderAPIKeyRequest) => Promise<ProviderCredentialStatus>
  deleteProviderAPIKey: (provider: string) => Promise<void>
  previewVideoGen: (request: PreviewVideoGenRequest) => Promise<VideoGenPreview>
  startVideoGen: (request: StartVideoGenRequest) => Promise<MediaTask>
  cancelVideoTask: (taskID: string, projectID: string) => Promise<MediaTask>
  listMediaTasks: (projectID: string) => Promise<MediaTaskSummary[]>
  getMediaTask: (taskID: string, projectID: string) => Promise<MediaTask>
  importLocalImage: (request: ImportLocalImageRequest) => Promise<GraphMutationReceipt>
  extractVideoFrame: (request: ExtractVideoFrameRequest) => Promise<GraphMutationReceipt>
  chainTailFrameToVideoGen: (request: ChainTailFrameRequest) => Promise<ChainTailFrameResult>
  pickLocalImageFile?: () => Promise<string>
}

export const FALLBACK_SEEDANCE_MODELS: SeedanceModelSpec[] = [
  {
    id: 'doubao-seedance-1-5-pro-251215',
    displayName: 'Seedance 1.5 Pro',
    defaultResolution: VideoResolution.VideoResolution720p,
    defaultDurationSec: 5,
    capabilities: {
      textToVideo: true,
      firstFrame: true,
      firstLastFrame: true,
      multiReferenceImages: true,
      maxReferenceImages: 4,
      allowFrameWithReferenceImages: false,
      referenceAudio: false,
      referenceVideo: false,
      supportedResolutions: [
        VideoResolution.VideoResolution480p,
        VideoResolution.VideoResolution720p,
        VideoResolution.VideoResolution1080p,
      ],
      supportedAspectRatios: [
        VideoAspectRatio.VideoRatio16x9,
        VideoAspectRatio.VideoRatio9x16,
        VideoAspectRatio.VideoRatio1x1,
        VideoAspectRatio.VideoRatio4x3,
        VideoAspectRatio.VideoRatio3x4,
        VideoAspectRatio.VideoRatio21x9,
        VideoAspectRatio.VideoRatioAdaptive,
      ],
      minDurationSec: 4,
      maxDurationSec: 12,
      supportsAutoDuration: true,
      supportsGenerateAudio: true,
    },
  },
  {
    id: 'doubao-seedance-2-0',
    displayName: 'Seedance 2.0',
    defaultResolution: VideoResolution.VideoResolution720p,
    defaultDurationSec: 5,
    capabilities: {
      textToVideo: true,
      firstFrame: true,
      firstLastFrame: true,
      multiReferenceImages: true,
      maxReferenceImages: 10,
      allowFrameWithReferenceImages: true,
      referenceAudio: false,
      referenceVideo: false,
      supportedResolutions: [
        VideoResolution.VideoResolution480p,
        VideoResolution.VideoResolution720p,
        VideoResolution.VideoResolution1080p,
        VideoResolution.VideoResolution4K,
      ],
      supportedAspectRatios: [
        VideoAspectRatio.VideoRatio16x9,
        VideoAspectRatio.VideoRatio9x16,
        VideoAspectRatio.VideoRatio1x1,
        VideoAspectRatio.VideoRatio4x3,
        VideoAspectRatio.VideoRatio3x4,
        VideoAspectRatio.VideoRatio21x9,
        VideoAspectRatio.VideoRatioAdaptive,
      ],
      minDurationSec: 4,
      maxDurationSec: 12,
      supportsAutoDuration: true,
      supportsGenerateAudio: true,
    },
  },
  {
    id: 'doubao-seedance-2-5-260628',
    displayName: 'Seedance 2.5',
    defaultResolution: VideoResolution.VideoResolution720p,
    defaultDurationSec: 5,
    capabilities: {
      textToVideo: true,
      firstFrame: true,
      firstLastFrame: true,
      multiReferenceImages: true,
      maxReferenceImages: 30,
      allowFrameWithReferenceImages: true,
      referenceAudio: false,
      referenceVideo: false,
      supportedResolutions: [
        VideoResolution.VideoResolution480p,
        VideoResolution.VideoResolution720p,
        VideoResolution.VideoResolution1080p,
        VideoResolution.VideoResolution4K,
      ],
      supportedAspectRatios: [
        VideoAspectRatio.VideoRatio16x9,
        VideoAspectRatio.VideoRatio9x16,
        VideoAspectRatio.VideoRatio1x1,
        VideoAspectRatio.VideoRatio4x3,
        VideoAspectRatio.VideoRatio3x4,
        VideoAspectRatio.VideoRatio21x9,
        VideoAspectRatio.VideoRatioAdaptive,
      ],
      minDurationSec: 4,
      maxDurationSec: 30,
      supportsAutoDuration: true,
      supportsGenerateAudio: true,
    },
  },
  {
    id: 'doubao-seedance-2-5-flash',
    displayName: 'Seedance 2.5 Flash',
    defaultResolution: VideoResolution.VideoResolution720p,
    defaultDurationSec: 5,
    capabilities: {
      textToVideo: true,
      firstFrame: true,
      firstLastFrame: true,
      multiReferenceImages: true,
      maxReferenceImages: 10,
      allowFrameWithReferenceImages: true,
      referenceAudio: false,
      referenceVideo: false,
      supportedResolutions: [
        VideoResolution.VideoResolution480p,
        VideoResolution.VideoResolution720p,
        VideoResolution.VideoResolution1080p,
        VideoResolution.VideoResolution4K,
      ],
      supportedAspectRatios: [
        VideoAspectRatio.VideoRatio16x9,
        VideoAspectRatio.VideoRatio9x16,
        VideoAspectRatio.VideoRatio1x1,
        VideoAspectRatio.VideoRatio4x3,
        VideoAspectRatio.VideoRatio3x4,
        VideoAspectRatio.VideoRatio21x9,
        VideoAspectRatio.VideoRatioAdaptive,
      ],
      minDurationSec: 4,
      maxDurationSec: 30,
      supportsAutoDuration: true,
      supportsGenerateAudio: true,
    },
  },
]

const VALID_TASK_STATUSES: ReadonlySet<string> = new Set([
  MediaTaskStatus.MediaTaskSubmitting,
  MediaTaskStatus.MediaTaskQueued,
  MediaTaskStatus.MediaTaskRunning,
  MediaTaskStatus.MediaTaskDownloading,
  MediaTaskStatus.MediaTaskVerifying,
  MediaTaskStatus.MediaTaskSucceeded,
  MediaTaskStatus.MediaTaskFailed,
  MediaTaskStatus.MediaTaskCanceled,
])

function isMediaTaskEvent(value: unknown): value is MediaTaskEvent {
  if (!isRecord(value)) return false
  return typeof value.projectId === 'string' && value.projectId.length > 0
    && typeof value.taskId === 'string' && value.taskId.length > 0
    && typeof value.nodeId === 'string' && value.nodeId.length > 0
    && typeof value.status === 'string' && VALID_TASK_STATUSES.has(value.status)
    && typeof value.updatedAt === 'string'
}

export function decodeMediaTaskEvent(payload: unknown): MediaTaskEvent | null {
  const event = eventData(payload)
  return isMediaTaskEvent(event) ? event : null
}

export function subscribeMediaTaskEvents(listener: (event: MediaTaskEvent) => void): () => void {
  return Events.On('mediagen:task', (payload: unknown) => {
    const event = decodeMediaTaskEvent(payload)
    if (event) listener(event)
  })
}

export async function listMediaTasks(projectID: string): Promise<MediaTaskSummary[]> {
  return (await MediaGenService.ListMediaTasks(projectID)) ?? []
}

export async function pickLocalImageFile(): Promise<string> {
  const selected = await Dialogs.OpenFile({
    Title: '选择本地图像文件',
    CanChooseFiles: true,
    CanChooseDirectories: false,
    AllowsMultipleSelection: false,
    Filters: [
      { DisplayName: '图像文件 (*.png;*.jpg;*.jpeg;*.webp)', Pattern: '*.png;*.jpg;*.jpeg;*.webp' },
    ],
  })
  return typeof selected === 'string' ? selected.trim() : ''
}

export function buildNodeMediaUrl(
  projectId: string,
  nodeId: string,
  version: number,
  artifactId: string,
  asset: NodeMediaAssetKind = 'primary',
): string {
  const params = new URLSearchParams({
    projectId,
    nodeId,
    version: String(version),
    asset,
  })
  if (artifactId) params.set('v', artifactId)
  return `/__audioui__/media?${params.toString()}`
}

export const mediaGenAPI: MediaGenAPI = {
  listVideoModels: async () => (await MediaGenService.ListVideoModels()) ?? [],
  getProviderCredentialStatus: (provider) => MediaGenService.GetProviderCredentialStatus(provider),
  setProviderAPIKey: (request) => MediaGenService.SetProviderAPIKey(request),
  deleteProviderAPIKey: (provider) => MediaGenService.DeleteProviderAPIKey(provider),
  previewVideoGen: (request) => MediaGenService.PreviewVideoGen(request),
  startVideoGen: (request) => MediaGenService.StartVideoGen(request),
  cancelVideoTask: (taskID, projectID) => MediaGenService.CancelVideoTask(taskID, projectID),
  listMediaTasks,
  getMediaTask: (taskID, projectID) => MediaGenService.GetMediaTask(taskID, projectID),
  importLocalImage: (request) => MediaGenService.ImportLocalImage(request),
  extractVideoFrame: (request) => MediaGenService.ExtractVideoFrame(request),
  chainTailFrameToVideoGen: (request) => MediaGenService.ChainTailFrameToVideoGen(request),
  pickLocalImageFile,
}
