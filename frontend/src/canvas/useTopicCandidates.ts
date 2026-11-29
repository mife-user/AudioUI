import { useEffect, useMemo, useRef, useState } from 'react'
import type { Node } from '../../bindings/audio-ui/internal/domain/entity'
import type { GraphAPI, TopicCandidateFixture } from './graphApi'

type CandidateReadEntry = {
  signature: string
  candidates?: TopicCandidateFixture[]
  loading: boolean
  error?: string
}

type CandidateReadState = {
  projectId: string
  entries: Record<string, CandidateReadEntry>
}

type CandidateReadQuery = {
  nodeId: string
  signature: string
}

type Params = {
  projectId: string
  projectRevision: number
  nodes: Node[] | undefined
  api: GraphAPI
  fixtures?: Record<string, TopicCandidateFixture[]>
}

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) return String((error as { message: unknown }).message)
  return String(error)
}

function candidateQueryKey(nodes: Node[] | undefined): string {
  const queries: CandidateReadQuery[] = []
  for (const node of nodes ?? []) {
    if (node.type !== 'topic' || !node.rounds?.length) continue
    const latest = node.rounds.reduce((current, round) => round.n > current.n ? round : current)
    if (latest.kind !== 'topics') continue
    queries.push({
      nodeId: node.id,
      signature: JSON.stringify([latest.n, latest.kind, latest.artifactId]),
    })
  }
  queries.sort((a, b) => a.nodeId.localeCompare(b.nodeId))
  return JSON.stringify(queries)
}

export function useTopicCandidates({ projectId, projectRevision, nodes, api, fixtures }: Params) {
  const [state, setState] = useState<CandidateReadState>({ projectId: '', entries: {} })
  const stateRef = useRef(state)
  const currentProjectId = useRef(projectId)
  stateRef.current = state
  currentProjectId.current = projectId

  const queryKey = useMemo(() => candidateQueryKey(nodes), [nodes])
  const queries = useMemo(() => JSON.parse(queryKey) as CandidateReadQuery[], [queryKey])
  const stateForProject = state.projectId === projectId ? state : null
  const data = useMemo(() => {
    if (fixtures !== undefined) return { candidates: fixtures, loading: {} as Record<string, boolean>, errors: {} as Record<string, string> }
    const candidates: Record<string, TopicCandidateFixture[]> = {}
    const loading: Record<string, boolean> = {}
    const errors: Record<string, string> = {}
    for (const query of queries) {
      const entry = stateForProject?.entries[query.nodeId]
      if (!entry || entry.signature !== query.signature) continue
      if (entry.candidates !== undefined) candidates[query.nodeId] = entry.candidates
      if (entry.loading) loading[query.nodeId] = true
      if (entry.error) errors[query.nodeId] = entry.error
    }
    return { candidates, loading, errors }
  }, [fixtures, queries, stateForProject])

  useEffect(() => {
    if (fixtures !== undefined) {
      setState({ projectId, entries: {} })
      return undefined
    }
    let cancelled = false
    const currentEntries = stateRef.current.projectId === projectId ? stateRef.current.entries : {}
    const nextEntries: Record<string, CandidateReadEntry> = {}
    const queriesToRead: CandidateReadQuery[] = []
    for (const query of queries) {
      const previous = currentEntries[query.nodeId]
      if (previous?.signature === query.signature && previous.candidates !== undefined) {
        nextEntries[query.nodeId] = previous
        continue
      }
      nextEntries[query.nodeId] = { signature: query.signature, loading: true }
      queriesToRead.push(query)
    }
    setState({ projectId, entries: nextEntries })
    for (const query of queriesToRead) {
      void api.getTopicCandidates(query.nodeId, projectId).then((candidates) => {
        if (cancelled || currentProjectId.current !== projectId) return
        setState((current) => {
          if (current.projectId !== projectId || current.entries[query.nodeId]?.signature !== query.signature) return current
          return {
            ...current,
            entries: { ...current.entries, [query.nodeId]: { signature: query.signature, candidates, loading: false } },
          }
        })
      }).catch((failure: unknown) => {
        if (cancelled || currentProjectId.current !== projectId) return
        setState((current) => {
          if (current.projectId !== projectId || current.entries[query.nodeId]?.signature !== query.signature) return current
          return {
            ...current,
            entries: { ...current.entries, [query.nodeId]: { signature: query.signature, loading: false, error: errorMessage(failure) } },
          }
        })
      })
    }
    return () => { cancelled = true }
  }, [api, fixtures, projectId, projectRevision, queryKey, queries])

  return data
}
