import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { OutputKind, PendingStatus } from '../../bindings/audio-ui/internal/domain/valueobject'
import type { PendingDetail, PendingSummary } from '../../bindings/audio-ui/internal/domain/entity'
import { usePendingController } from './usePendingController'

function summary(id: string): PendingSummary {
  return {
    id,
    nodeId: 'n_agent',
    runId: `r_${id}`,
    chainId: 'c_agent',
    kind: OutputKind.OutputKindTopics,
    status: PendingStatus.PendingPending,
    summary: '待应用结果',
  }
}

function detail(id: string): PendingDetail {
  return {
    pending: {
      ...summary(id),
      payload: `pending/${id}.json`,
      chainPath: ['n_agent'],
      createdAt: '2026-11-17T00:00:00Z',
    },
    rawPayload: '',
  } as PendingDetail
}

const defaultPending = [summary('pending_one')]

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((resolvePromise) => { resolve = resolvePromise })
  return { promise, resolve }
}

type Props = {
  projectId?: string | null
  pending?: PendingSummary[]
  onGetPending?: (id: string, projectId: string) => Promise<PendingDetail>
  onApplyPending?: (id: string, force: boolean, projectId: string) => Promise<void>
  onDiscardPending?: (id: string, projectId: string) => Promise<void>
  onRefreshWorkspace?: () => Promise<void>
}

function PendingControllerHarness({
  projectId = 'p_one',
  pending = defaultPending,
  onGetPending = async (id) => detail(id),
  onApplyPending = async () => undefined,
  onDiscardPending = async () => undefined,
  onRefreshWorkspace = async () => undefined,
}: Props) {
  const controller = usePendingController({
    projectId,
    nodes: [],
    pending,
    onGetPending,
    onApplyPending,
    onDiscardPending,
    onRefreshWorkspace,
  })

  return (
    <div>
      {pending.map((item) => (
        <button key={item.id} onClick={() => void controller.selectFromConsole(item.id)}>{`读取 ${item.id}`}</button>
      ))}
      <button onClick={() => void controller.apply()}>应用</button>
      <button onClick={() => void controller.retryWorkspace()}>重试同步</button>
      <output data-testid="detail">{controller.selectedPendingDetail?.pending.id ?? '无'}</output>
      <output data-testid="force">{String(controller.forceConfirmation)}</output>
      <output data-testid="resolved">{String(controller.resolved)}</output>
      <output data-testid="sync-error">{controller.syncError}</output>
    </div>
  )
}

describe('usePendingController', () => {
  it('ignores a pending detail that returns after another result is selected', async () => {
    const first = deferred<PendingDetail>()
    const second = deferred<PendingDetail>()
    const onGetPending = vi.fn((id: string) => id === 'pending_one' ? first.promise : second.promise)
    render(<PendingControllerHarness pending={[summary('pending_one'), summary('pending_two')]} onGetPending={onGetPending} />)

    fireEvent.click(screen.getByRole('button', { name: '读取 pending_one' }))
    fireEvent.click(screen.getByRole('button', { name: '读取 pending_two' }))
    await act(async () => {
      first.resolve(detail('pending_one'))
      await first.promise
    })
    expect(screen.getByTestId('detail')).toHaveTextContent('无')

    await act(async () => {
      second.resolve(detail('pending_two'))
      await second.promise
    })
    expect(screen.getByTestId('detail')).toHaveTextContent('pending_two')
  })

  it('ignores a pending detail that returns after the project changes', async () => {
    const request = deferred<PendingDetail>()
    const onGetPending = vi.fn(() => request.promise)
    const { rerender } = render(<PendingControllerHarness onGetPending={onGetPending} />)

    fireEvent.click(screen.getByRole('button', { name: '读取 pending_one' }))
    rerender(<PendingControllerHarness projectId="p_two" onGetPending={onGetPending} />)
    await act(async () => {
      request.resolve(detail('pending_one'))
      await request.promise
    })

    expect(screen.getByTestId('detail')).toHaveTextContent('无')
  })

  it('requires explicit force confirmation for a changed topic context', async () => {
    const onApplyPending = vi.fn().mockRejectedValue(new Error('CONTEXT_CHANGED'))
    render(<PendingControllerHarness onApplyPending={onApplyPending} />)

    fireEvent.click(screen.getByRole('button', { name: '读取 pending_one' }))
    await waitFor(() => expect(screen.getByTestId('detail')).toHaveTextContent('pending_one'))
    fireEvent.click(screen.getByRole('button', { name: '应用' }))

    await waitFor(() => expect(screen.getByTestId('force')).toHaveTextContent('true'))
    expect(onApplyPending).toHaveBeenCalledWith('pending_one', false, 'p_one')
  })

  it('does not repeat a successful apply when workspace refresh fails and is retried', async () => {
    const onApplyPending = vi.fn().mockResolvedValue(undefined)
    const onRefreshWorkspace = vi.fn()
      .mockRejectedValueOnce(new Error('快照读取失败'))
      .mockResolvedValueOnce(undefined)
    render(<PendingControllerHarness onApplyPending={onApplyPending} onRefreshWorkspace={onRefreshWorkspace} />)

    fireEvent.click(screen.getByRole('button', { name: '读取 pending_one' }))
    await waitFor(() => expect(screen.getByTestId('detail')).toHaveTextContent('pending_one'))
    fireEvent.click(screen.getByRole('button', { name: '应用' }))

    await waitFor(() => expect(screen.getByTestId('resolved')).toHaveTextContent('true'))
    expect(screen.getByTestId('sync-error')).toHaveTextContent('操作已成功，但工程状态同步失败')
    fireEvent.click(screen.getByRole('button', { name: '重试同步' }))

    await waitFor(() => expect(screen.getByTestId('sync-error')).toBeEmptyDOMElement())
    expect(onApplyPending).toHaveBeenCalledOnce()
    expect(onRefreshWorkspace).toHaveBeenCalledTimes(2)
  })
})
