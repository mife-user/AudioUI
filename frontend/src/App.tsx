import { useCallback, useEffect, useRef, useState } from 'react'
import { fetchEnvironment, fetchRecentLogs, type EnvironmentDTO, type LogEntryDTO } from './api/system'
import type { RunStartOptions } from './api/runs'
import { pendingAPI } from './api/pending'
import type { GraphMutationReceipt } from '../bindings/audio-ui/internal/domain/entity'
import { useWorkspaceBridge } from './hooks/useWorkspaceBridge'
import { PendingControllerProvider, usePendingController } from './hooks/usePendingController'
import { RunRequestProvider } from './hooks/RunRequestContext'
import { selectHasActiveMediaTask, useMediaTaskStore } from './stores/mediaTaskStore'
import { useRunStore } from './stores/runStore'
import { useWorkspaceStore } from './stores/workspaceStore'
import { AboutDialog } from './ui/AboutDialog'
import { ApplicationCloseGuard } from './ui/ApplicationCloseGuard'
import { AgentConsole } from './ui/AgentConsole'
import { CLIInstallBanner } from './ui/CLIInstallBanner'
import { AppShell } from './ui/AppShell'
import { SystemDrawer } from './ui/SystemDrawer'
import { WorkbenchTopbar } from './ui/WorkbenchTopbar'
import { WorkspacePage } from './ui/WorkspacePage'

function messageOf(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

function App() {
  const bridge = useWorkspaceBridge()
  const workspaceStatus = useWorkspaceStore((store) => store.status)
  const workspaceSnapshot = useWorkspaceStore((store) => store.snapshot)
  const draftFlushRef = useRef<((projectId: string) => Promise<boolean>) | null>(null)
  const workspaceError = useWorkspaceStore((store) => store.error)
  const runViews = useRunStore((store) => store.runs)
  const runSummaries = useRunStore((store) => store.summaries)
  const selectedRunId = useRunStore((store) => store.selectedRunId)
  const selectedRun = useRunStore((store) => selectedRunId ? store.runs[selectedRunId] : undefined)
  const [env, setEnv] = useState<EnvironmentDTO | null>(null)
  const [logs, setLogs] = useState<LogEntryDTO[]>([])
  const logsRequestInFlight = useRef(false)
  const [systemOpen, setSystemOpen] = useState(false)
  const [aboutOpen, setAboutOpen] = useState(false)
  const [consoleCollapsed, setConsoleCollapsed] = useState(true)
  const [cliBannerDismissed, setCliBannerDismissed] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [logsLoading, setLogsLoading] = useState(false)
  const [environmentError, setEnvironmentError] = useState('')
  const [logError, setLogError] = useState('')
  const [consoleError, setConsoleError] = useState('')

  const loadEnv = useCallback(async (refresh: boolean) => {
    if (refresh) setRefreshing(true)
    try {
      setEnv(await fetchEnvironment(refresh))
      setEnvironmentError('')
    } catch (err) {
      setEnvironmentError(`环境检查失败：${messageOf(err)}`)
    } finally {
      setRefreshing(false)
    }
  }, [])

  const loadLogs = useCallback(async () => {
    if (logsRequestInFlight.current) return
    logsRequestInFlight.current = true
    setLogsLoading(true)
    try {
      setLogs(await fetchRecentLogs(150))
      setLogError('')
    } catch (err) {
      setLogError(`读取日志失败：${messageOf(err)}`)
    } finally {
      logsRequestInFlight.current = false
      setLogsLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadEnv(false)
  }, [loadEnv])

  useEffect(() => {
    if (!systemOpen) return
    void loadLogs()
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void loadLogs()
    }, 5000)
    return () => window.clearInterval(timer)
  }, [systemOpen, loadLogs])

  const registerDraftFlush = useCallback((flush: (projectId: string) => Promise<boolean>) => {
    draftFlushRef.current = flush
    return () => {
      if (draftFlushRef.current === flush) draftFlushRef.current = null
    }
  }, [])
  const prepareProjectChange = useCallback(async (discardDrafts: boolean) => {
    if (discardDrafts) return
    const projectId = useWorkspaceStore.getState().snapshot?.project?.id
    if (!projectId) return
    const flush = draftFlushRef.current
    if (!flush) throw new Error('DRAFT_SAVE_FAILED: 当前工程草稿保护尚未就绪，未切换工程。')
    try {
      if (!await flush(projectId)) throw new Error('工程快照同步仍未完成。')
    } catch (failure) {
      throw new Error(`DRAFT_SAVE_FAILED: ${messageOf(failure)}`)
    }
  }, [])
  const flushCurrentProjectDrafts = useCallback(async () => {
    const projectId = useWorkspaceStore.getState().snapshot?.project?.id
    if (!projectId) return true
    const flush = draftFlushRef.current
    if (!flush) throw new Error('当前工程草稿保护尚未就绪。')
    if (!await flush(projectId)) throw new Error('工程快照同步仍未完成。')
    return true
  }, [])
  const createProject = useCallback(async (name: string, discardDrafts = false) => {
    await prepareProjectChange(discardDrafts)
    await bridge.createProject(name)
  }, [bridge, prepareProjectChange])
  const openProject = useCallback(async (projectId: string, discardDrafts = false) => {
    await prepareProjectChange(discardDrafts)
    await bridge.openProject(projectId)
  }, [bridge, prepareProjectChange])
  const refreshGraph = useCallback((receipt: GraphMutationReceipt) => bridge.syncGraphMutation(receipt), [bridge])
  const startNodeRun = useCallback((nodeId: string, projectId: string, options?: RunStartOptions) => bridge.startRun(nodeId, projectId, options), [bridge])
  const onSelectRun = useCallback((runId: string) => bridge.selectRun(runId), [bridge])
  const onRetryRun = useCallback((runId: string) => bridge.retryRun(runId), [bridge])
  const onGetPending = useCallback((id: string, projectId: string) => pendingAPI.getPending(id, projectId), [])
  const onApplyPending = useCallback(async (id: string, force: boolean, projectId: string) => {
    await pendingAPI.applyPending(id, force, projectId)
  }, [])
  const onDiscardPending = useCallback(async (id: string, projectId: string) => {
    await pendingAPI.discardPending(id, projectId)
  }, [])
  const onRefreshWorkspace = useCallback(() => bridge.retryWorkspace(), [bridge])
  const pendingController = usePendingController({
    projectId: workspaceSnapshot?.project?.id ?? null,
    nodes: workspaceSnapshot?.nodes ?? [],
    pending: workspaceSnapshot?.pending ?? [],
    onGetPending,
    onApplyPending,
    onDiscardPending,
    onRefreshWorkspace,
  })

  const onPermission = useCallback(async (runId: string, requestId: string, decision: 'allow' | 'allow_session' | 'deny') => {
    setConsoleError('')
    try {
      await bridge.respondPermission(runId, requestId, decision)
    } catch (err) {
      setConsoleError(`权限响应失败：${messageOf(err)}`)
      throw err
    }
  }, [bridge])

  const onQuestion = useCallback(async (runId: string, requestId: string, answer: string, via: string) => {
    setConsoleError('')
    try {
      await bridge.respondQuestion(runId, requestId, answer, via)
    } catch (err) {
      setConsoleError(`问题回答失败：${messageOf(err)}`)
      throw err
    }
  }, [bridge])

  const onInterrupt = useCallback(async (runId: string) => {
    setConsoleError('')
    try {
      await bridge.interrupt(runId)
    } catch (err) {
      setConsoleError(`停止运行失败：${messageOf(err)}`)
    }
  }, [bridge])

  const hasActiveMediaTask = useMediaTaskStore(selectHasActiveMediaTask)
  const isBusy = hasActiveMediaTask || (workspaceSnapshot?.runs?.some((run) => run.status === 'starting' || run.status === 'running') ?? false)
  const version = env?.version || 'dev'

  return (
    <AppShell>
      <WorkbenchTopbar
        project={workspaceSnapshot?.project ?? null}
        environment={env}
        busy={isBusy}
        version={version}
        onNewProject={createProject}
        onOpenProject={openProject}
        onAbout={() => setAboutOpen(true)}
        onSystem={() => setSystemOpen(true)}
      />
      {environmentError ? <div className="workspace-banner" role="alert">{environmentError}</div> : null}
      {env && !env.cli.installed && !cliBannerDismissed ? <CLIInstallBanner onDismiss={() => setCliBannerDismissed(true)} /> : null}
      <RunRequestProvider
        projectId={workspaceSnapshot?.project?.id ?? null}
        runViews={runViews}
        onPermission={onPermission}
        onQuestion={onQuestion}
      >
        <PendingControllerProvider controller={pendingController}>
          <div className="workspace-layout">
            <WorkspacePage
              status={workspaceStatus}
              snapshot={workspaceSnapshot}
              error={workspaceError}
              onRetry={() => bridge.retryWorkspace()}
              onGraphMutation={refreshGraph}
              onRegisterDraftFlush={registerDraftFlush}
              onStartRun={startNodeRun}
            />
            <AgentConsole
              runs={runSummaries}
              projectId={workspaceSnapshot?.project?.id ?? null}
              nodes={workspaceSnapshot?.nodes ?? []}
              runViews={runViews}
              selectedRunId={selectedRunId}
              selectedRun={selectedRun}
              actionError={consoleError}
              collapsed={consoleCollapsed}
              onToggle={() => setConsoleCollapsed((value) => !value)}
              onSelectRun={onSelectRun}
              onRetryRun={onRetryRun}
              onPermission={onPermission}
              onQuestion={onQuestion}
              onInterrupt={onInterrupt}
              pendingController={pendingController}
            />
          </div>
        </PendingControllerProvider>
      </RunRequestProvider>
      <SystemDrawer
        open={systemOpen}
        env={env}
        logs={logs}
        refreshing={refreshing}
        logsLoading={logsLoading}
        error={environmentError}
        logError={logError}
        onRefreshEnv={() => void loadEnv(true)}
        onRefreshLogs={() => void loadLogs()}
        onClose={() => setSystemOpen(false)}
      />
      <AboutDialog open={aboutOpen} env={env} onClose={() => setAboutOpen(false)} />
      <ApplicationCloseGuard onFlush={flushCurrentProjectDrafts} />
    </AppShell>
  )
}

export default App
