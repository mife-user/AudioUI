import { useCallback, useEffect, useState } from 'react'
import type { ProviderCredentialStatus } from '../../bindings/audio-ui/internal/domain/valueobject'
import { mediaGenAPI as defaultMediaGenAPI, type MediaGenAPI } from '../api/mediagen'
import { useMediaTaskStore } from '../stores/mediaTaskStore'

type Props = {
  api?: Pick<MediaGenAPI, 'getProviderCredentialStatus' | 'setProviderAPIKey' | 'deleteProviderAPIKey'>
}

type CredentialProviderID = 'seedance' | 'openai_tts' | 'openai_asr'

type ProviderMeta = {
  id: CredentialProviderID
  tabLabel: string
  inputLabel: string
  placeholder: string
  hint: string
  savedNotice: string
  deletedNotice: string
}

const PROVIDERS: ProviderMeta[] = [
  {
    id: 'seedance',
    tabLabel: 'Seedance 视频',
    inputLabel: '火山方舟 Seedance API Key',
    placeholder: '输入火山方舟 Ark API Key',
    hint: '火山方舟 Ark API Key 使用 Windows DPAPI 加密存于程序目录 data/secrets.dpapi，绝不写入工程或日志。',
    savedNotice: '已加密保存 Seedance API Key。',
    deletedNotice: '已清除 Seedance API Key。',
  },
  {
    id: 'openai_tts',
    tabLabel: 'OpenAI TTS',
    inputLabel: 'OpenAI 兼容 TTS API Key',
    placeholder: '输入 OpenAI 兼容 TTS API Key',
    hint: 'OpenAI 兼容云端语音合成密钥（openai_tts）使用 Windows DPAPI 加密存于 data/secrets.dpapi，Edge TTS 无需密钥。',
    savedNotice: '已加密保存 OpenAI TTS API Key。',
    deletedNotice: '已清除 OpenAI TTS API Key。',
  },
  {
    id: 'openai_asr',
    tabLabel: 'OpenAI ASR',
    inputLabel: 'OpenAI 兼容 ASR API Key',
    placeholder: '输入 OpenAI 兼容语音对齐 API Key',
    hint: 'OpenAI 兼容云端 Whisper 语音对齐密钥（openai_asr）使用 Windows DPAPI 加密存于 data/secrets.dpapi，仅在显式选择云端对齐时使用。',
    savedNotice: '已加密保存 OpenAI ASR API Key。',
    deletedNotice: '已清除 OpenAI ASR API Key。',
  },
]

function messageOf(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

export function MediaCredentialPanel({ api = defaultMediaGenAPI }: Props) {
  const [activeProvider, setActiveProvider] = useState<CredentialProviderID>('seedance')
  const [statusByProvider, setStatusByProvider] = useState<Partial<Record<CredentialProviderID, ProviderCredentialStatus>>>({})
  const [apiKeyInput, setApiKeyInput] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const meta = PROVIDERS.find((item) => item.id === activeProvider) ?? PROVIDERS[0]
  const status = statusByProvider[activeProvider] ?? null

  const loadStatus = useCallback(async (provider: CredentialProviderID) => {
    setLoading(true)
    setError('')
    try {
      const next = await api.getProviderCredentialStatus(provider)
      setStatusByProvider((current) => ({ ...current, [provider]: next }))
      useMediaTaskStore.getState().setCredentialStatus(next)
    } catch (failure) {
      setError(`读取凭据状态失败：${messageOf(failure)}`)
    } finally {
      setLoading(false)
    }
  }, [api])

  useEffect(() => {
    setApiKeyInput('')
    setNotice('')
    void loadStatus(activeProvider)
  }, [activeProvider, loadStatus])

  async function handleSave() {
    const trimmed = apiKeyInput.trim()
    if (!trimmed || saving) return
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const next = await api.setProviderAPIKey({ provider: activeProvider, apiKey: trimmed })
      setStatusByProvider((current) => ({ ...current, [activeProvider]: next }))
      useMediaTaskStore.getState().setCredentialStatus(next)
      setApiKeyInput('')
      setNotice(meta.savedNotice)
    } catch (failure) {
      setError(`保存失败：${messageOf(failure)}`)
    } finally {
      setSaving(false)
    }
  }

  async function handleDelete() {
    if (saving || !status?.configured) return
    setSaving(true)
    setError('')
    setNotice('')
    try {
      await api.deleteProviderAPIKey(activeProvider)
      const next: ProviderCredentialStatus = { provider: activeProvider, configured: false }
      setStatusByProvider((current) => ({ ...current, [activeProvider]: next }))
      useMediaTaskStore.getState().setCredentialStatus(next)
      setNotice(meta.deletedNotice)
    } catch (failure) {
      setError(`清除失败：${messageOf(failure)}`)
    } finally {
      setSaving(false)
    }
  }

  const stateText = loading
    ? '读取中…'
    : status?.configured
      ? `已配置 · ${status.maskedHint || '****'}`
      : '未配置'

  return (
    <section className="card media-credential-panel" aria-labelledby="media-cred-title">
      <div className="card-head">
        <span className="card-title" id="media-cred-title">媒体与语音凭据（DPAPI）</span>
        <span className={`meta-state${status?.configured ? '' : ' warn'}`} role="status">{stateText}</span>
      </div>
      <div className="media-credential-tabs" role="tablist" aria-label="媒体凭据供应商">
        {PROVIDERS.map((item) => (
          <button
            key={item.id}
            type="button"
            role="tab"
            className={`version-badge media-credential-tab${activeProvider === item.id ? ' is-active' : ''}`}
            aria-selected={activeProvider === item.id}
            disabled={saving}
            onClick={() => setActiveProvider(item.id)}
          >
            {item.tabLabel}
          </button>
        ))}
      </div>
      <p className="media-credential-hint">
        {meta.hint}
      </p>
      <div className="media-credential-row">
        <input
          type="password"
          aria-label={meta.inputLabel}
          className="multimodal-input"
          value={apiKeyInput}
          disabled={saving}
          placeholder={meta.placeholder}
          onChange={(event) => setApiKeyInput(event.currentTarget.value)}
        />
        <button
          type="button"
          className="version-badge"
          disabled={saving || !apiKeyInput.trim()}
          onClick={() => void handleSave()}
        >
          {saving ? '保存中…' : '保存密钥'}
        </button>
        <button
          type="button"
          className="version-badge"
          disabled={saving || !status?.configured}
          onClick={() => void handleDelete()}
        >
          清除密钥
        </button>
      </div>
      {notice ? <p className="media-credential-notice" role="status">{notice}</p> : null}
      {error ? <p className="agent-banner" role="alert">{error}</p> : null}
    </section>
  )
}
