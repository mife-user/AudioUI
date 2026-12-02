import { Dialogs } from '@wailsio/runtime'
import { MediaService } from '../../bindings/audio-ui/internal/handler'
import type {
  GetNodeTimingRequest,
  ImportLocalAudioRequest,
  PreviewAudioSynthesisRequest,
  RealignAudioRequest,
  SynthesizeAudioRequest,
} from '../../bindings/audio-ui/internal/handler'
import type {
  AudioSynthesisPreview,
  GraphMutationReceipt,
} from '../../bindings/audio-ui/internal/domain/entity'
import type {
  EdgeTTSVoiceSpec,
  TimingManifest,
} from '../../bindings/audio-ui/internal/domain/valueobject'

export type MediaAPI = {
  listEdgeTTSVoices: () => Promise<EdgeTTSVoiceSpec[]>
  previewAudioSynthesis: (request: PreviewAudioSynthesisRequest) => Promise<AudioSynthesisPreview>
  synthesizeAudio: (request: SynthesizeAudioRequest) => Promise<GraphMutationReceipt>
  importLocalAudio: (request: ImportLocalAudioRequest) => Promise<GraphMutationReceipt>
  realignAudio: (request: RealignAudioRequest) => Promise<GraphMutationReceipt>
  getNodeTiming: (request: GetNodeTimingRequest) => Promise<TimingManifest>
  pickLocalAudioFile?: () => Promise<string>
  pickLocalSubtitleFile?: () => Promise<string>
}

export const FALLBACK_EDGE_TTS_VOICES: EdgeTTSVoiceSpec[] = [
  { id: 'zh-CN-XiaoxiaoNeural', displayName: '晓晓（中文女声·默认）', locale: 'zh-CN', gender: 'Female' },
  { id: 'zh-CN-YunxiNeural', displayName: '云希（中文男声）', locale: 'zh-CN', gender: 'Male' },
  { id: 'zh-CN-YunjianNeural', displayName: '云健（中文解说男声）', locale: 'zh-CN', gender: 'Male' },
  { id: 'zh-CN-XiaoyiNeural', displayName: '晓伊（中文活力女声）', locale: 'zh-CN', gender: 'Female' },
  { id: 'zh-TW-HsiaoChenNeural', displayName: '晓臻（繁体中文女声）', locale: 'zh-TW', gender: 'Female' },
  { id: 'ja-JP-NanamiNeural', displayName: '七海（日语女声）', locale: 'ja-JP', gender: 'Female' },
  { id: 'en-US-AriaNeural', displayName: 'Aria（英语女声）', locale: 'en-US', gender: 'Female' },
  { id: 'en-US-GuyNeural', displayName: 'Guy（英语男声）', locale: 'en-US', gender: 'Male' },
]

export async function pickLocalAudioFile(): Promise<string> {
  const selected = await Dialogs.OpenFile({
    Title: '选择本地音频文件',
    CanChooseFiles: true,
    CanChooseDirectories: false,
    AllowsMultipleSelection: false,
    Filters: [
      { DisplayName: '音频文件 (*.mp3;*.wav;*.flac;*.m4a;*.aac;*.ogg)', Pattern: '*.mp3;*.wav;*.flac;*.m4a;*.aac;*.ogg' },
    ],
  })
  return typeof selected === 'string' ? selected.trim() : ''
}

export async function pickLocalSubtitleFile(): Promise<string> {
  const selected = await Dialogs.OpenFile({
    Title: '选择本地 SRT 字幕文件',
    CanChooseFiles: true,
    CanChooseDirectories: false,
    AllowsMultipleSelection: false,
    Filters: [
      { DisplayName: 'SubRip 字幕 (*.srt)', Pattern: '*.srt' },
    ],
  })
  return typeof selected === 'string' ? selected.trim() : ''
}

export const mediaAPI: MediaAPI = {
  listEdgeTTSVoices: async () => (await MediaService.ListEdgeTTSVoices()) ?? [],
  previewAudioSynthesis: (request) => MediaService.PreviewAudioSynthesis(request),
  synthesizeAudio: (request) => MediaService.SynthesizeAudio(request),
  importLocalAudio: (request) => MediaService.ImportLocalAudio(request),
  realignAudio: (request) => MediaService.RealignAudio(request),
  getNodeTiming: (request) => MediaService.GetNodeTiming(request),
  pickLocalAudioFile,
  pickLocalSubtitleFile,
}
