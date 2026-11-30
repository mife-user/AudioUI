import type { RefObject } from 'react'
import type { Edge as ProjectEdge, Node } from '../../bindings/audio-ui/internal/domain/entity'
import { isMultimodalNodeType } from './flowModel'
import type { DisconnectIntent, RelationPopoverState } from './useCanvasRelations'

function edgeSlotSummary(edge?: Pick<ProjectEdge, 'sourcePort' | 'edgeRole'>): string | null {
  if (!edge) return null
  const sourcePort = edge.sourcePort || 'default'
  const edgeRole = edge.edgeRole || 'default'
  if (sourcePort === 'default' && edgeRole === 'default') return null
  return `端口 ${sourcePort} · 槽位 ${edgeRole}`
}

type RelationPopoverProps = {
  projectId: string
  relationPopover: RelationPopoverState | null
  relationEdge?: ProjectEdge
  relationSource?: Node
  relationTarget?: Node
  relationLocked: boolean
  relationDisabled: boolean
  relationVersionSaving: boolean
  relationPopoverRef: RefObject<HTMLDivElement | null>
  relationCloseRef: RefObject<HTMLButtonElement | null>
  onCloseRelation: (returnFocus?: boolean) => void
  onUpdateEdgeScriptVersion: (edge: ProjectEdge, version: number) => Promise<void>
  onRequestConnectionEdit: (intent: DisconnectIntent) => void
}

export function CanvasEdgeRelationPopover({
  projectId,
  relationPopover,
  relationEdge,
  relationSource,
  relationTarget,
  relationLocked,
  relationDisabled,
  relationVersionSaving,
  relationPopoverRef,
  relationCloseRef,
  onCloseRelation,
  onUpdateEdgeScriptVersion,
  onRequestConnectionEdit,
}: RelationPopoverProps) {
  if (!relationPopover || !relationEdge || !relationSource || !relationTarget) return null
  const slotSummary = edgeSlotSummary(relationEdge)
  const fixedMultimodalVersion = isMultimodalNodeType(relationSource.type) && (relationEdge.sourceVersion ?? 0) > 0
    ? relationEdge.sourceVersion
    : 0
  return (
    <section
      ref={relationPopoverRef}
      className="canvas-edge-relation-popover"
      role="dialog"
      aria-labelledby="canvas-edge-relation-title"
      style={{ left: relationPopover.x, top: relationPopover.y }}
      onPointerDown={(event) => event.stopPropagation()}
      onClick={(event) => event.stopPropagation()}
      onKeyDown={(event) => {
        if (event.key !== 'Escape') return
        event.preventDefault()
        onCloseRelation(true)
      }}
    >
      <div className="canvas-edge-relation-head">
        <strong id="canvas-edge-relation-title">{relationSource.title} → {relationTarget.title}</strong>
        <button ref={relationCloseRef} type="button" className="canvas-toolbar-btn" aria-label="关闭连接操作" onClick={() => onCloseRelation(true)}>×</button>
      </div>
      {relationEdge.kind === 'candidate_source' ? (
        <p>候选生成来源 · 不可断开或改接。</p>
      ) : (
        <>
          {slotSummary ? <p>{slotSummary}</p> : null}
          {fixedMultimodalVersion > 0 ? <p>已固定版本 v{fixedMultimodalVersion}</p> : null}
          {relationSource.type === 'script' ? (
            <label>
              固定版本
              <select
                aria-label={`为 ${relationSource.title} → ${relationTarget.title} 固定 Script 版本`}
                value={relationEdge.sourceVersion ?? 0}
                disabled={relationDisabled || relationVersionSaving}
                onChange={(event) => void onUpdateEdgeScriptVersion(relationEdge, Number(event.currentTarget.value))}
              >
                <option value={0}>未绑定</option>
                {relationSource.scriptVersions?.map((version) => <option key={version.n} value={version.n}>v{version.n}</option>)}
              </select>
            </label>
          ) : isMultimodalNodeType(relationSource.type) ? (
            <label>
              固定版本
              <select
                aria-label={`为 ${relationSource.title} → ${relationTarget.title} 固定输入版本`}
                value={relationEdge.sourceVersion ?? 0}
                disabled={relationDisabled || relationVersionSaving}
                onChange={(event) => void onUpdateEdgeScriptVersion(relationEdge, Number(event.currentTarget.value))}
              >
                <option value={0}>未绑定</option>
                {relationSource.assetVersions?.map((version) => <option key={version.n} value={version.n}>v{version.n}</option>)}
              </select>
            </label>
          ) : null}
          <div className="canvas-edge-relation-actions">
            {relationLocked ? <span>运行锁定中</span> : null}
            <button
              type="button"
              className="canvas-toolbar-btn"
              disabled={relationDisabled}
              aria-label={`断开 ${relationSource.title} 到 ${relationTarget.title}`}
              onClick={() => onRequestConnectionEdit({
                projectId,
                edgeId: relationEdge.id,
                sourceId: relationEdge.sourceNodeId,
                targetId: relationEdge.targetNodeId,
              })}
            >断开连接</button>
          </div>
        </>
      )}
    </section>
  )
}

type DisconnectConfirmationProps = {
  projectId: string
  confirmIntent: DisconnectIntent | null
  confirmEdge?: ProjectEdge
  sourceTitle: string
  targetTitle: string
  connectSubmitting: boolean
  pendingSync: boolean
  confirmCancelRef: RefObject<HTMLButtonElement | null>
  onDismiss: (force?: boolean) => void
  onSubmit: () => Promise<void>
}

export function CanvasDisconnectConfirmation({
  projectId,
  confirmIntent,
  confirmEdge,
  sourceTitle,
  targetTitle,
  connectSubmitting,
  pendingSync,
  confirmCancelRef,
  onDismiss,
  onSubmit,
}: DisconnectConfirmationProps) {
  if (!confirmIntent) return null
  const slotSummary = edgeSlotSummary(confirmEdge)
  return (
    <div className="canvas-confirm-backdrop" role="presentation" onMouseDown={(event) => {
      if (event.target === event.currentTarget && !connectSubmitting) onDismiss()
    }}>
      <section className="canvas-confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="connection-edit-title" onKeyDown={(event) => {
        if (event.key === 'Escape') {
          event.preventDefault()
          if (!connectSubmitting) onDismiss()
          return
        }
        if (event.key !== 'Tab') return
        const focusable = [...event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), [tabindex]:not([tabindex="-1"])')]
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
      }}>
        <h2 id="connection-edit-title">确认断开连接</h2>
        <p>断开 <strong>{sourceTitle}</strong> → <strong>{targetTitle}</strong>。</p>
        {slotSummary ? <p>{slotSummary}</p> : null}
        <ul>
          <li>断开不移动或删除工作区文件；工作区与当前路径不匹配时不能运行。</li>
        </ul>
        <div className="canvas-confirm-actions">
          <button ref={confirmCancelRef} type="button" className="canvas-toolbar-btn" disabled={connectSubmitting} onClick={() => onDismiss()}>取消</button>
          <button
            type="button"
            className="canvas-toolbar-btn canvas-confirm-primary"
            disabled={confirmIntent.projectId !== projectId || connectSubmitting || pendingSync}
            onClick={() => void onSubmit()}
          >
            {connectSubmitting ? '提交中…' : '确认断开'}
          </button>
        </div>
      </section>
    </div>
  )
}
