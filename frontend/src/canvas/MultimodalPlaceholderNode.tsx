import { memo } from 'react'
import { Handle, Position, type NodeProps } from '@xyflow/react'
import { isMultimodalNodeType, nodeHandleLayoutKey, type CanvasFlowNode, type MultimodalNodeType } from './flowModel'
import { NodeCollapseControl, NodeResizeHandles, NodeSizeControl } from './NodeLayoutControls'
import { useMeasuredNodeHandles } from './useMeasuredNodeHandles'

const MULTIMODAL_KIND_LABELS: Record<MultimodalNodeType, string> = {
  storyboard: '分镜',
  image: '图像',
  image_gen: '生图',
  audio: '配音',
  video_gen: '视频生成',
  video_compose: '视频合成',
}

/**
 * 多模态节点占位降级组件：在 V1-4 完整多模态交互开放前，
 * 为 6 类多模态节点提供统一的画布端口测量、折叠/尺寸控制与只读版本展示。
 */
export const MultimodalPlaceholderNode = memo(function MultimodalPlaceholderNode({ id, data, selected }: NodeProps<CanvasFlowNode>) {
  const { node, runningLocked, pathHighlighted, mutationsDisabled, projectId } = data
  const nodeType: MultimodalNodeType = isMultimodalNodeType(node.type) ? node.type : 'storyboard'
  const inputId = `${nodeType}-input`
  const outputId = `${nodeType}-output`
  const requiredHandles = [
    { id: inputId, type: 'target' as const },
    { id: outputId, type: 'source' as const },
  ]
  useMeasuredNodeHandles(
    id,
    nodeHandleLayoutKey(nodeType, data),
    projectId ?? '',
    requiredHandles,
    data.onNodeHandlesMeasured,
  )

  const assetVersions = node.assetVersions ?? []
  const latestVersion = assetVersions[assetVersions.length - 1]
  const statusText = runningLocked
    ? '运行中 · 只读'
    : node.stale
      ? '上游已变化'
      : latestVersion
        ? `v${latestVersion.n}`
        : null

  return (
    <>
      <NodeResizeHandles nodeId={id} visible={selected && !node.collapsed} disabled={mutationsDisabled} />
      <article className={`canvas-node multimodal-placeholder-node${pathHighlighted ? ' is-path' : ''}${runningLocked ? ' is-running-locked' : ''}${node.locked ? ' is-content-locked' : ''}${node.stale ? ' is-stale' : ''}${node.collapsed ? ' is-collapsed' : ''}`}>
        <Handle
          id={inputId}
          type="target"
          position={Position.Left}
          isConnectable={!runningLocked}
          isConnectableStart={false}
          isConnectableEnd={!runningLocked}
          aria-label={`连接到 ${node.title}`}
          className="node-input-handle"
        />
        <header className="canvas-node-head">
          <span className="canvas-node-kind">{MULTIMODAL_KIND_LABELS[nodeType]}</span>
          <strong title={node.title}>{node.title}</strong>
          {statusText ? <span className="canvas-node-status">{statusText}</span> : null}
          {!node.collapsed ? <NodeSizeControl node={node} disabled={mutationsDisabled} onApply={data.onSetNodeLayout} /> : null}
          <NodeCollapseControl node={node} disabled={mutationsDisabled} onToggle={data.onSetNodeCollapsed} />
        </header>
        <div id={`node-content-${node.id}`} className="canvas-node-content nowheel" hidden={Boolean(node.collapsed)}>
          <p className="canvas-node-hint">已保存版本：{assetVersions.length}</p>
          <p className="canvas-node-hint">多模态节点交互将在 V1-4 开放</p>
        </div>
        <Handle
          id={outputId}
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
