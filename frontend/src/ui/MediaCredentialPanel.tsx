import { useCallback, useEffect, useState } from 'react'
import type { ProviderCredentialStatus } from '../../bindings/audio-ui/internal/domain/valueobject'
import { mediaGenAPI as defaultMediaGenAPI, type MediaGenAPI } from '../api/mediagen'
import { useMediaTaskStore } from '../stores/mediaTaskStore'

type Props = {
  api?: Pick<MediaGenAPI, 'getProviderCredentialStatus' | 'setProviderAPIKey' | 'deleteProviderAPIKey'>
}

function messageOf(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

export function MediaCredentialPanel({ api = defaultMediaGenAPI }: Props) {
  const [status, setStatus] = useState<ProviderCredentialStatus | null>(null)
  const [apiKeyInput, setApiKeyInput] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const loadStatus = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const next = await api.getProviderCredentialStatus('seedance')
      setStatus(next)
      useMediaTaskStore.getState().setCredentialStatus(next)
    } catch (failure) {
      setError(`读取凭据状态失败：${messageOf(failure)}`)
    } finally {
      setLoading(false)
    }
  }, [api])

  useEffect(() => {
    void loadStatus()
  }, [loadStatus])

  async function handleSave() {
    const trimmed = apiKeyInput.trim()
    if (!trimmed || saving) return
    setSaving(true)
    setError('')
    setNotice('')
    try {
      const next = await api.setProviderAPIKey({ provider: 'seedance', apiKey: trimmed })
      setStatus(next)
      useMediaTaskStore.getState().setCredentialStatus(next)
      setApiKeyInput('')
      setNotice('已加密保存 Seedance API Key。')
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
      await api.deleteProviderAPIKey('seedance')
      const next: ProviderCredentialStatus = { provider: 'seedance', configured: false }
      setStatus(next)
      useMediaTaskStore.getState().setCredentialStatus(next)
      setNotice('已清除 Seedance API Key。')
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
        <span className="card-title" id="media-cred-title">媒体生成凭据（Seedance）</span>
        <span className={`meta-state${status?.configured ? '' : ' warn'}`} role="status">{stateText}</span>
      </div>
      <p className="media-credential-hint">
        火山方舟 Ark API Key 使用 Windows DPAPI 加密存于程序目录 <code>data/secrets.dpapi</code>，绝不写入工程或日志。
      </p>
      <div className="media-credential-row">
        <input
          type="password"
          aria-label="火山方舟 Seedance API Key"
          className="multimodal-input"
          value={apiKeyInput}
          disabled={saving}
          placeholder="输入火山方舟 Ark API Key"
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
