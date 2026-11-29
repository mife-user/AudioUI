import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LogEntryDTO } from './api/system'
import App from './App'

const mocks = vi.hoisted(() => ({
  fetchEnvironment: vi.fn(),
  fetchRecentLogs: vi.fn(),
  bridge: {
    createProject: vi.fn(),
    openProject: vi.fn(),
    syncGraphMutation: vi.fn(),
    startRun: vi.fn(),
    selectRun: vi.fn(),
    retryRun: vi.fn(),
    retryWorkspace: vi.fn(),
    respondPermission: vi.fn(),
    respondQuestion: vi.fn(),
    interrupt: vi.fn(),
  },
}))

vi.mock('./api/system', () => ({
  fetchEnvironment: mocks.fetchEnvironment,
  fetchRecentLogs: mocks.fetchRecentLogs,
}))

vi.mock('./api/pending', () => ({
  pendingAPI: {
    getPending: vi.fn(),
    applyPending: vi.fn(),
    discardPending: vi.fn(),
  },
}))

vi.mock('./hooks/useWorkspaceBridge', () => ({
  useWorkspaceBridge: () => mocks.bridge,
}))

vi.mock('./hooks/usePendingController', () => ({
  usePendingController: () => ({}),
  PendingControllerProvider: ({ children }: { children: ReactNode }) => <>{children}</>,
}))

vi.mock('./hooks/RunRequestContext', () => ({
  RunRequestProvider: ({ children }: { children: ReactNode }) => <>{children}</>,
}))

vi.mock('./ui/AboutDialog', () => ({ AboutDialog: () => null }))
vi.mock('./ui/ApplicationCloseGuard', () => ({ ApplicationCloseGuard: () => null }))
vi.mock('./ui/AgentConsole', () => ({ AgentConsole: () => null }))
vi.mock('./ui/CLIInstallBanner', () => ({ CLIInstallBanner: () => null }))
vi.mock('./ui/AppShell', () => ({ AppShell: ({ children }: { children: ReactNode }) => <>{children}</> }))
vi.mock('./ui/WorkbenchTopbar', () => ({
  WorkbenchTopbar: ({ onSystem }: { onSystem: () => void }) => <button onClick={onSystem}>打开系统</button>,
}))
vi.mock('./ui/WorkspacePage', () => ({ WorkspacePage: () => null }))
vi.mock('./ui/SystemDrawer', () => ({
  SystemDrawer: ({ open, logs, onRefreshLogs }: { open: boolean; logs: unknown[]; onRefreshLogs: () => void }) => open ? (
    <section>
      <button onClick={onRefreshLogs}>刷新日志</button>
      <output data-testid="logs">{JSON.stringify(logs)}</output>
    </section>
  ) : null,
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((resolvePromise) => { resolve = resolvePromise })
  return { promise, resolve }
}

describe('App log polling', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    mocks.fetchEnvironment.mockReset().mockResolvedValue(null)
    mocks.fetchRecentLogs.mockReset()
  })

  afterEach(() => {
    cleanup()
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  it('does not overlap a slow poll with the next interval or manual refresh', async () => {
    const first = deferred<LogEntryDTO[]>()
    const second = deferred<LogEntryDTO[]>()
    mocks.fetchRecentLogs.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)

    render(<App />)
    fireEvent.click(screen.getByRole('button', { name: '打开系统' }))
    expect(mocks.fetchRecentLogs).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: '刷新日志' }))
    await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
    expect(mocks.fetchRecentLogs).toHaveBeenCalledTimes(1)

    await act(async () => {
      first.resolve([{ message: '第一批日志' } as LogEntryDTO])
      await first.promise
    })
    expect(screen.getByTestId('logs')).toHaveTextContent('第一批日志')

    await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
    expect(mocks.fetchRecentLogs).toHaveBeenCalledTimes(2)
    await act(async () => {
      second.resolve([{ message: '第二批日志' } as LogEntryDTO])
      await second.promise
    })
    expect(screen.getByTestId('logs')).toHaveTextContent('第二批日志')
  })
})
