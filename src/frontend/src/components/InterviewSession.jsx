import React, { useState, useEffect, useRef } from 'react'
import '../monacoSetup'
import Editor from '@monaco-editor/react'
import katex from 'katex'
import 'katex/dist/katex.min.css'
import {
  fetchTracks,
  createInterview,
  getInterview,
  startRound,
  saveDraft,
  runRound,
  finishRound,
  submitRating,
  getReport,
  publishReport,
  sendAssistantMessage,
  recordAssistantDecision,
  generateLLMReview,
  summarizeNotes,
  fetchPools,
  createPool,
  createVerifiedCodingPilot,
  createResearchDraft,
  fetchLLMConfig,
  revokeSessionLLMKey,
  setSessionLLM,
  getInterviewerToken,
  setInterviewerToken,
  captureInterviewerAccess,
  pairInterviewer,
  signOutInterviewer
} from '../interviewApi'
import ResearchQuestionDraft from './ResearchQuestionDraft'
import VerifiedCodingPilot, {
  codingPilotAvailability,
  filterUsablePools,
  isPoolUsableForTrack,
  resolvePoolSelection
} from './VerifiedCodingPilot'
import VerifiedCodingExamples, { resolveSampleLoad } from './VerifiedCodingExamples'
import LocalPairing from './LocalPairing'
import {
  createRunState,
  beginRun,
  markRunEdit,
  completeRun,
  failRun,
  extractRoundSnapshot,
  formatDraftStatus,
  syncDraftNotes,
  draftNotesPayload,
  copyInterviewId,
  buildInitialRatingValues,
  validateRatingForm,
  hasActiveInterviewRound,
  RunOutputCard,
  FinishConfirmationBar,
  InterviewReportView,
  TrackCardList,
  RoundNavList
} from './InterviewUI'

function getTheme(isDarkMode) {
  if (isDarkMode) {
    return {
      primary: '#3B82F6',
      secondary: '#1F2937',
      background: '#0F172A',
      surface: '#1E293B',
      surfaceHover: '#334155',
      text: '#F8FAFC',
      textSecondary: '#94A3B8',
      border: '#334155',
      success: '#34D399',
      error: '#F87171',
      warning: '#FBBF24',
      codeBackground: '#0B1120'
    }
  }
  return {
    primary: '#2563EB',
    secondary: '#F9FAFB',
    background: '#FFFFFF',
    surface: '#F9FAFB',
    surfaceHover: '#F3F4F6',
    text: '#111827',
    textSecondary: '#6B7280',
    border: '#E5E7EB',
    success: '#10B981',
    error: '#EF4444',
    warning: '#F59E0B',
    codeBackground: '#F3F4F6'
  }
}

function formatSeconds(totalSeconds) {
  const clamped = Math.max(0, Math.floor(totalSeconds || 0))
  const hours = Math.floor(clamped / 3600)
  const minutes = Math.floor((clamped % 3600) / 60)
  const seconds = clamped % 60
  const pad = (n) => (n < 10 ? `0${n}` : `${n}`)
  if (hours > 0) {
    return `${hours}:${pad(minutes)}:${pad(seconds)}`
  }
  return `${pad(minutes)}:${pad(seconds)}`
}

// Same language mapping the practice editor uses, so syntax highlighting matches.
function monacoLanguage(language) {
  const map = {
    python: 'python', cpp: 'cpp', c: 'c', java: 'java', kotlin: 'kotlin',
    scala: 'scala', go: 'go', rust: 'rust', swift: 'swift', ruby: 'ruby',
    javascript: 'javascript', typescript: 'typescript', bash: 'shell',
    sh: 'shell', sql: 'sql'
  }
  return map[language] || 'plaintext'
}

function defaultFileName(language) {
  if (language === 'cpp') {
    return 'Main.cpp'
  }
  return 'Main.py'
}

function buildInitialDraft(round) {
  return extractRoundSnapshot(round)
}

// Typeset math with KaTeX, which is bundled locally. Nothing is fetched from a CDN, so
// this works in a network-isolated interview.
function MathBlock({ tex, theme }) {
  const ref = useRef(null)
  useEffect(() => {
    if (!ref.current) return
    try {
      katex.render(tex, ref.current, { throwOnError: false, displayMode: true })
    } catch (err) {
      if (ref.current) ref.current.textContent = tex
    }
  }, [tex])
  return (
    <div
      ref={ref}
      style={{
        margin: '8px 0',
        padding: '8px',
        borderRadius: '4px',
        backgroundColor: theme.codeBackground,
        color: theme.text,
        overflowX: 'auto',
        fontSize: '14px'
      }}
    />
  )
}

// A ```math fenced block is typeset; other fenced blocks stay as code.
function splitMathBlocks(text) {
  const parts = []
  const source = typeof text === 'string' ? text : ''
  const fence = /```(math)?\n([\s\S]*?)```/g
  let last = 0
  let match = fence.exec(source)
  while (match) {
    if (match.index > last) {
      parts.push({ kind: 'text', value: source.slice(last, match.index) })
    }
    parts.push({ kind: match[1] ? 'math' : 'code', value: match[2] })
    last = fence.lastIndex
    match = fence.exec(source)
  }
  if (last < source.length) {
    parts.push({ kind: 'text', value: source.slice(last) })
  }
  return parts
}

function buildInitialRating(round) {
  return buildInitialRatingValues(round)
}

function clampScore(value) {
  const num = parseInt(value, 10)
  if (Number.isNaN(num)) {
    return 0
  }
  if (num < 0) {
    return 0
  }
  if (num > 4) {
    return 4
  }
  return num
}

function formatApiError(err, fallback) {
  const msg = err && err.message ? err.message : ''
  if (msg === 'interviewer token required' || msg.toLowerCase().includes('interviewer token required')) {
    return 'Enter your interviewer token and select Check access.'
  }
  return msg || fallback
}

export default function InterviewSession({ isDarkMode, initialIntent = 'start', onActiveRoundChange }) {
  const theme = getTheme(Boolean(isDarkMode))

  const [tracks, setTracks] = useState([])
  const [tracksLoading, setTracksLoading] = useState(true)
  const [selectedTrackId, setSelectedTrackId] = useState('')
  const [candidateLabel, setCandidateLabel] = useState('')
  // Question pools: generated once from the same fields as the practice generator.
  const [pools, setPools] = useState([])
  const [selectedPoolId, setSelectedPoolId] = useState('')
  const [poolForm, setPoolForm] = useState({ company: '', role: '', level: '', count: 5 })
  const [poolBusy, setPoolBusy] = useState(false)
  const [researchForm, setResearchForm] = useState({ track: 'swe', level: 'mid' })
  const [researchBusy, setResearchBusy] = useState(false)
  const [researchPreview, setResearchPreview] = useState(null)
  const [llmConfig, setLlmConfig] = useState(null)
  const [llmSelection, setLlmSelection] = useState({ provider: '', model: '' })
  // The provider key is separate from the interviewer token and never enters browser storage.
  const [providerKey, setProviderKey] = useState('')
  const [llmBusy, setLlmBusy] = useState(false)
  const providers = Array.isArray(llmConfig?.providers) ? llmConfig.providers : []
  const selectedProvider = providers.find((p) => p.id === llmSelection.provider)
  const canUseTemporaryKey = Boolean(llmConfig?.temporaryKeysAllowed && typeof window !== 'undefined' && window.isSecureContext)
  const canConfigureLLM = Boolean(llmConfig?.interviewerAuthorized)
  const pilotAvailability = codingPilotAvailability(selectedTrackId, llmConfig)
  const canUseCodingPilot = pilotAvailability === 'ready'
  const needsPairingForAssistant = llmConfig?.interviewerAccessMode === 'local-pairing' && !canConfigureLLM
  const canEnterSetupKey = canUseTemporaryKey && Boolean(selectedProvider?.temporaryKeySupported)
  const setupModelReady = Boolean(llmSelection.model && (selectedProvider?.configured || (canEnterSetupKey && providerKey.trim())))

  const [session, setSession] = useState(null)
  const [existingSessionId, setExistingSessionId] = useState('')
  const existingSessionInputRef = useRef(null)
  const [selectedRoundId, setSelectedRoundId] = useState('')
  const [remainingByRound, setRemainingByRound] = useState({})
  const [interviewerToken, setInterviewerTokenState] = useState(() => getInterviewerToken())
  const expiresAtByRoundRef = useRef({})
  const refetchedZeroRef = useRef(new Set())

  const [draftsByRound, setDraftsByRound] = useState({})
  const [runStateByRound, setRunStateByRound] = useState({})
  const [pendingFinishRoundId, setPendingFinishRoundId] = useState(null)
  const [copiedSessionId, setCopiedSessionId] = useState(false)
  const [stdinByRound, setStdinByRound] = useState({})
  const [selectedSampleByRound, setSelectedSampleByRound] = useState({})
  const [pendingSampleOverwriteByRound, setPendingSampleOverwriteByRound] = useState({})
  // The newest session revision applied, so a slow, older response cannot roll the screen back.
  const sessionRevRef = useRef({ id: null, rev: -1 })
  const [ratingsByRound, setRatingsByRound] = useState({})
  const [assistantByRound, setAssistantByRound] = useState({})
  const [assistantInput, setAssistantInput] = useState('')
  // Browser dictation. Web Speech is free, needs no key, and keeps audio on the device.
  const recognitionRef = useRef(null)
  const [listeningByRound, setListeningByRound] = useState({})
  const speechSupported = typeof window !== 'undefined' &&
    Boolean(window.SpeechRecognition || window.webkitSpeechRecognition)
  // Tracks what the human did with each AI draft: '', 'accepted', 'edited' or 'rejected'.
  // The code editor is the default; the plain scratchpad stays available as a fallback.
  const [useScratchpad, setUseScratchpad] = useState(false)

  const [report, setReport] = useState(null)
  const [showReport, setShowReport] = useState(false)

  const [busyAction, setBusyAction] = useState('')
  // Stop dictation if the component goes away, so a microphone is never left open.
  useEffect(() => () => {
    if (recognitionRef.current) {
      try { recognitionRef.current.stop() } catch (err) { /* already stopped */ }
    }
  }, [])
  const [errorMessage, setErrorMessage] = useState('')
  const [statusMessage, setStatusMessage] = useState('')

  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const hasActiveRound = hasActiveInterviewRound(session)

  useEffect(() => {
    if (typeof onActiveRoundChange === 'function') {
      onActiveRoundChange(hasActiveRound)
    }
  }, [hasActiveRound, onActiveRoundChange])

  useEffect(() => () => {
    if (typeof onActiveRoundChange === 'function') {
      onActiveRoundChange(false)
    }
  }, [onActiveRoundChange])

  useEffect(() => {
    if (!hasActiveRound || typeof window === 'undefined') return undefined
    const handleBeforeUnload = (event) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', handleBeforeUnload)
    return () => window.removeEventListener('beforeunload', handleBeforeUnload)
  }, [hasActiveRound])

  useEffect(() => {
    if (initialIntent === 'resume' && !session) {
      existingSessionInputRef.current?.focus()
    }
  }, [initialIntent, session])

  const loadTrackList = async () => {
    setTracksLoading(true)
    setErrorMessage('')
    try {
      const data = await fetchTracks()
      if (!mountedRef.current) return
      const list = data && Array.isArray(data.tracks) ? data.tracks : []
      setTracks(list)
      if (list.length > 0 && !selectedTrackId) {
        setSelectedTrackId(list[0].id)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to load interview tracks.'))
    } finally {
      if (mountedRef.current) {
        setTracksLoading(false)
      }
    }
  }

  useEffect(() => {
    loadTrackList()
    refreshInterviewerAccess()
  }, [])

  // Judging runs after a round freezes. While any round is still being graded, refresh the
  // session so the verdict appears without a manual reload.
  const activeSessionId = session ? session.id : null
  const gradingPending = Boolean(
    session && Array.isArray(session.rounds) && session.rounds.some((r) => r.judgeStatus === 'pending')
  )
  const gradingPollErrorRef = useRef('')
  useEffect(() => {
    if (!activeSessionId || !gradingPending) return undefined
    let cancelled = false
    let timeoutId = null

    const poll = async () => {
      const isCurrentAccess = captureInterviewerAccess()
      try {
        const data = await getInterview(activeSessionId)
        if (cancelled || !mountedRef.current || !isCurrentAccess()) return
        // Clear only an error that this poll set so unrelated errors stay visible.
        const pollError = gradingPollErrorRef.current
        if (pollError) {
          gradingPollErrorRef.current = ''
          setErrorMessage((prev) => (prev === pollError ? '' : prev))
        }
        if (data && data.session) {
          applySession(data.session, false)
        }
      } catch (err) {
        if (cancelled || !mountedRef.current || !isCurrentAccess()) return
        const msg = formatApiError(err, 'Could not refresh the grading status.')
        gradingPollErrorRef.current = msg
        setErrorMessage(msg)
      } finally {
        if (!cancelled && mountedRef.current) {
          timeoutId = setTimeout(poll, 2000)
        }
      }
    }

    timeoutId = setTimeout(poll, 2000)
    return () => {
      cancelled = true
      if (timeoutId !== null) {
        clearTimeout(timeoutId)
      }
    }
  }, [activeSessionId, gradingPending])

  const clearCredentialReadiness = (sessionId) => {
    setSession((prev) => prev?.llmCredentialReady !== undefined && prev.id === sessionId
      ? { ...prev, llmCredentialReady: undefined }
      : prev)
  }

  const handleInterviewerTokenChange = (value) => {
    setInterviewerTokenState(value)
    setInterviewerToken(value)
    setReport(null)
    setShowReport(false)
    if (session) clearCredentialReadiness(session.id)
    setProviderKey('')
    setLlmConfig((prev) => prev ? {
      ...prev,
      interviewerAuthorized: !prev.interviewerTokenRequired,
      temporaryKeysAllowed: false
    } : prev)
    setSelectedPoolId('')
    setPools([])
    setResearchPreview(null)
    setErrorMessage('')
    setStatusMessage('')
  }

  const applySession = (nextSession, resetEditors) => {
    // Responses can arrive out of order. Every save bumps the session's rev, so drop any
    // response older than what is already on screen.
    if (!nextSession) {
      sessionRevRef.current = { id: null, rev: -1 }
    } else if (typeof nextSession.rev === 'number') {
      const seen = sessionRevRef.current
      if (seen.id === nextSession.id && nextSession.rev < seen.rev) {
        return
      }
      sessionRevRef.current = { id: nextSession.id, rev: nextSession.rev }
    }
    setSession(nextSession)
    if (!nextSession || !Array.isArray(nextSession.rounds)) {
      return
    }
    if (resetEditors) {
      refetchedZeroRef.current.clear()
      setStdinByRound({})
      setRunStateByRound({})
      setPendingFinishRoundId(null)
      setSelectedSampleByRound({})
      setPendingSampleOverwriteByRound({})
    }
    const now = Date.now()
    const nextRemaining = {}
    const nextExpiresAt = {}
    for (let i = 0; i < nextSession.rounds.length; i++) {
      const r = nextSession.rounds[i]
      if (r && r.id) {
        const sec = typeof r.remainingSeconds === 'number' ? Math.max(0, Math.floor(r.remainingSeconds)) : 0
        nextRemaining[r.id] = sec
        if (r.status === 'active') {
          nextExpiresAt[r.id] = now + sec * 1000
          if (sec > 0) {
            refetchedZeroRef.current.delete(r.id)
          }
        } else {
          refetchedZeroRef.current.delete(r.id)
        }
      }
    }
    expiresAtByRoundRef.current = nextExpiresAt
    setRemainingByRound(nextRemaining)

    setDraftsByRound((prev) => {
      const next = resetEditors ? {} : { ...prev }
      for (let i = 0; i < nextSession.rounds.length; i++) {
        const r = nextSession.rounds[i]
        if (r?.id) {
          next[r.id] = next[r.id] ? syncDraftNotes(next[r.id], r.draft?.notes) : buildInitialDraft(r)
        }
      }
      return next
    })

    setRatingsByRound((prev) => {
      const next = resetEditors ? {} : { ...prev }
      for (let i = 0; i < nextSession.rounds.length; i++) {
        const r = nextSession.rounds[i]
        if (r && r.id && !next[r.id]) {
          next[r.id] = buildInitialRating(r)
        }
      }
      return next
    })
  }

  const refreshSessionFromServer = async (sessionId) => {
    if (!sessionId || !mountedRef.current) return null
    const isCurrentAccess = captureInterviewerAccess()
    try {
      const data = await getInterview(sessionId)
      if (!mountedRef.current || !isCurrentAccess()) return null
      if (data && data.session) {
        applySession(data.session, false)
        return data.session
      }
      return null
    } catch (err) {
      // Background sync failure should not disrupt active work.
      return null
    }
  }

  useEffect(() => {
    if (!session || !Array.isArray(session.rounds)) {
      return undefined
    }
    const activeRounds = session.rounds.filter((r) => r && r.status === 'active')
    if (activeRounds.length === 0) {
      return undefined
    }
    const tick = () => {
      const now = Date.now()
      const expiresMap = expiresAtByRoundRef.current
      const updates = {}
      const zeroedRoundIds = []
      for (let i = 0; i < activeRounds.length; i++) {
        const r = activeRounds[i]
        const exp = expiresMap[r.id]
        if (typeof exp !== 'number') continue
        const computed = Math.max(0, Math.ceil((exp - now) / 1000))
        updates[r.id] = computed
        if (computed === 0 && !refetchedZeroRef.current.has(r.id)) {
          refetchedZeroRef.current.add(r.id)
          zeroedRoundIds.push(r.id)
        }
      }
      setRemainingByRound((prev) => {
        let changed = false
        const next = { ...prev }
        const keys = Object.keys(updates)
        for (let i = 0; i < keys.length; i++) {
          const k = keys[i]
          if (prev[k] !== updates[k]) {
            next[k] = updates[k]
            changed = true
          }
        }
        return changed ? next : prev
      })
      if (zeroedRoundIds.length > 0) {
        refreshSessionFromServer(session.id).then((refreshedSession) => {
          if (!mountedRef.current) return
          if (!refreshedSession) {
            // Allow the next tick to retry if the refetch failed so a frozen round is not missed.
            for (let i = 0; i < zeroedRoundIds.length; i++) {
              refetchedZeroRef.current.delete(zeroedRoundIds[i])
            }
            return
          }
          // Server deadline may be slightly after the client's floored countdown; retry on later ticks until frozen.
          const rounds = Array.isArray(refreshedSession.rounds) ? refreshedSession.rounds : []
          for (let i = 0; i < zeroedRoundIds.length; i++) {
            const roundId = zeroedRoundIds[i]
            const refreshedRound = rounds.find((r) => r && r.id === roundId)
            if (refreshedRound && refreshedRound.status === 'active') {
              refetchedZeroRef.current.delete(roundId)
            }
          }
        })
      }
    }
    const intervalId = setInterval(tick, 1000)
    return () => clearInterval(intervalId)
  }, [session])

  useEffect(() => {
    if (!session || !session.id) {
      return undefined
    }
    const sessionId = session.id
    const handleFocus = () => {
      refreshSessionFromServer(sessionId)
    }
    const handleVisibilityChange = () => {
      if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
        refreshSessionFromServer(sessionId)
      }
    }
    if (typeof window !== 'undefined') {
      window.addEventListener('focus', handleFocus)
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibilityChange)
    }
    return () => {
      if (typeof window !== 'undefined') {
        window.removeEventListener('focus', handleFocus)
      }
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibilityChange)
      }
    }
  }, [session && session.id])

  const refreshInterviewerAccess = async () => {
    const isCurrentAccess = captureInterviewerAccess()
    if (session) clearCredentialReadiness(session.id)
    setResearchPreview(null)
    setLlmBusy(true)
    setErrorMessage('')
    try {
      const data = await fetchLLMConfig()
      if (!mountedRef.current || !isCurrentAccess()) return
      setLlmConfig(data)
      const fallback = data?.default || { provider: '', model: '' }
      setLlmSelection((prev) => prev.provider && prev.model ? prev : fallback)
      if (!data.temporaryKeysAllowed) setProviderKey('')
      if (!data.interviewerAuthorized) {
        setReport((previous) => Array.isArray(previous?.rounds) ? null : previous)
        if (session) await refreshSessionFromServer(session.id)
        if (getInterviewerToken()) setErrorMessage('The interviewer token was not accepted.')
        return
      }
      if (session) {
        await refreshSessionFromServer(session.id)
      } else {
        await loadPools()
      }
    } catch (err) {
      if (!mountedRef.current || !isCurrentAccess()) return
      setErrorMessage(formatApiError(err, 'Failed to check interviewer access.'))
    } finally {
      if (mountedRef.current) setLlmBusy(false)
    }
  }

  const selectSetupModel = (provider, model) => {
    if (provider !== llmSelection.provider) setProviderKey('')
    setLlmSelection({ provider, model })
    setResearchPreview(null)
    const pool = pools.find((p) => p.id === selectedPoolId)
    if (pool?.provider && pool.model && (pool.provider !== provider || pool.model !== model)) {
      setSelectedPoolId('')
      setStatusMessage('The previous pool used a different model. Generate or select a matching pool before starting.')
    }
  }

  const selectQuestionPool = (id) => {
    setSelectedPoolId(id)
    const pool = pools.find((p) => p.id === id)
    if (pool?.provider && pool.model) {
      if (pool.provider !== llmSelection.provider) setProviderKey('')
      setLlmSelection({ provider: pool.provider, model: pool.model })
      setResearchPreview(null)
    }
  }

  const setupLLM = () => {
    if (!canConfigureLLM || !llmSelection.provider || !llmSelection.model) return undefined
    const apiKey = canEnterSetupKey ? providerKey.trim() : ''
    return { ...llmSelection, ...(apiKey ? { apiKey } : {}) }
  }

  const handleSetLLM = async (provider, model, apiKey) => {
    if (!session || llmBusy || busyAction) return
    setLlmBusy(true)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await setSessionLLM(session.id, provider, model, apiKey)
      if (!mountedRef.current) return
      applySession(data.session, false)
      setProviderKey('')
      setStatusMessage(apiKey ? 'Temporary provider key is active for this interview.' : `Model set to ${provider} / ${model}.`)
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to update interview inference.'))
    } finally {
      if (mountedRef.current) setLlmBusy(false)
    }
  }

  const handleRevokeKey = async () => {
    if (!session || llmBusy || busyAction) return
    setLlmBusy(true)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await revokeSessionLLMKey(session.id)
      if (!mountedRef.current) return
      applySession(data.session, false)
      setProviderKey('')
      setStatusMessage('Temporary provider key removed. Inference is paused until a new key is entered.')
    } catch (err) {
      if (mountedRef.current) setErrorMessage(formatApiError(err, 'Failed to remove the temporary provider key.'))
    } finally {
      if (mountedRef.current) setLlmBusy(false)
    }
  }

  useEffect(() => {
    if (!selectedPoolId) return
    const resolution = resolvePoolSelection(selectedPoolId, pools, selectedTrackId, pilotAvailability)
    if (resolution.stale) {
      setSelectedPoolId('')
      setStatusMessage(resolution.reason)
    }
  }, [selectedPoolId, pools, selectedTrackId, pilotAvailability])

  const handleStartSession = async () => {
    if (!selectedTrackId || busyAction) return
    if (selectedPoolId) {
      const poolResolution = resolvePoolSelection(selectedPoolId, pools, selectedTrackId, pilotAvailability)
      if (!poolResolution.valid) {
        setSelectedPoolId('')
        setErrorMessage(poolResolution.reason)
        return
      }
    }
    setBusyAction('create')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await createInterview(selectedTrackId, candidateLabel, selectedPoolId, setupLLM())
      if (!mountedRef.current) return
      setProviderKey('')
      setResearchPreview(null)
      const created = data && data.session ? data.session : null
      if (!created) {
        throw new Error('Server did not return a session.')
      }
      applySession(created, true)
      setReport(null)
      setShowReport(false)
      const firstRounds = Array.isArray(created.rounds) ? created.rounds : []
      setSelectedRoundId(firstRounds.length > 0 ? firstRounds[0].id : '')
      if (created.poolLabel) {
        setStatusMessage(`Drew questions from pool: ${created.poolLabel}`)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to start session.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleOpenSession = async (event) => {
    event.preventDefault()
    const id = existingSessionId.trim()
    if (!id || busyAction || poolBusy || llmBusy) return
    setBusyAction('open')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await getInterview(id)
      if (!mountedRef.current) return
      if (!data?.session) throw new Error('Server did not return a session.')
      setProviderKey('')
      setResearchPreview(null)
      setExistingSessionId('')
      applySession(data.session, true)
      const openRound = data.session.rounds?.find((r) => r.status === 'active') || data.session.rounds?.[0]
      setSelectedRoundId(openRound?.id || '')
      setReport(null)
      setShowReport(false)
    } catch (err) {
      if (mountedRef.current) setErrorMessage(formatApiError(err, 'Failed to open the interview.'))
    } finally {
      if (mountedRef.current) setBusyAction('')
    }
  }

  const loadPools = async () => {
    const isCurrentAccess = captureInterviewerAccess()
    try {
      const data = await fetchPools()
      if (!mountedRef.current || !isCurrentAccess()) return
      setPools(Array.isArray(data && data.pools) ? data.pools : [])
    } catch (err) {
      if (!mountedRef.current || !isCurrentAccess()) return
      setErrorMessage(formatApiError(err, 'Failed to load question pools.'))
    }
  }

  const handleCreatePool = async (verifiedPilot = false) => {
    const isCurrentAccess = captureInterviewerAccess()
    const llm = setupLLM()
    const targetTrackId = selectedTrackId
    if (poolBusy || llmBusy || researchBusy || busyAction || !llm || (verifiedPilot && (!canUseCodingPilot || !setupModelReady))) return
    if (!poolForm.company.trim() || !poolForm.role.trim() || !poolForm.level.trim()) {
      setErrorMessage('Company, role and level are required to generate a pool.')
      return
    }
    setPoolBusy(true)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const metadata = {
        company: poolForm.company.trim(),
        role: poolForm.role.trim(),
        level: poolForm.level.trim(),
        llm
      }
      const data = verifiedPilot
        ? await createVerifiedCodingPilot({ ...metadata, interviewType: targetTrackId })
        : await createPool({ ...metadata, count: parseInt(poolForm.count, 10) || 5 })
      if (!mountedRef.current || !isCurrentAccess()) return
      const pool = data?.pool
      if (pool?.id) {
        const { id, label, kind, track, provider, model, generatedAt, questions } = pool
        const summary = { id, label, kind, track, provider, model, generatedAt, count: questions?.length || 0 }
        setPools(previous => [summary, ...previous.filter(item => item.id !== id)])
        const matchesCurrentSelection = !verifiedPilot || isPoolUsableForTrack(summary, selectedTrackId, codingPilotAvailability(selectedTrackId, llmConfig))
        if (matchesCurrentSelection) {
          setSelectedPoolId(pool.id)
          setStatusMessage(verifiedPilot
            ? 'Verified and selected one coding question. Create a session to use it in the unaided coding round.'
            : `Generated ${pool.questions ? pool.questions.length : 0} questions for ${pool.label}.`)
        } else {
          setStatusMessage('Generated pool does not match the current track or pilot availability and was not selected.')
        }
      }
    } catch (err) {
      if (!mountedRef.current || !isCurrentAccess()) return
      setErrorMessage(formatApiError(err, 'Failed to generate a question pool.'))
    } finally {
      if (mountedRef.current) {
        setPoolBusy(false)
      }
    }
  }

  const handleGenerateResearchDraft = async () => {
    const isCurrentAccess = captureInterviewerAccess()
    const llm = setupLLM()
    if (researchBusy || poolBusy || llmBusy || Boolean(busyAction) || !llm || !llmConfig?.researchSearchConfigured) return
    setResearchBusy(true)
    setResearchPreview(null)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await createResearchDraft({
        requestId: crypto.randomUUID(),
        track: researchForm.track,
        level: researchForm.level,
        llm
      })
      if (!mountedRef.current || !isCurrentAccess()) return
      setResearchPreview(data)
      setStatusMessage(`Generated practice-only researched draft: ${data?.draft?.title || 'Preview ready'}.`)
    } catch (err) {
      if (!mountedRef.current || !isCurrentAccess()) return
      setErrorMessage(formatApiError(err, 'Failed to generate researched coding draft.'))
    } finally {
      if (mountedRef.current) {
        setResearchBusy(false)
      }
    }
  }

  const markRoundRunStale = (roundId) => {
    setRunStateByRound((prev) => ({
      ...prev,
      [roundId]: markRunEdit(prev[roundId] || createRunState())
    }))
  }

  const updateDraftField = (roundId, field, value, fallbackRound) => {
    if (field === 'code' || field === 'language') {
      markRoundRunStale(roundId)
    }
    setDraftsByRound((prev) => {
      const current = prev[roundId] || buildInitialDraft(fallbackRound)
      return {
        ...prev,
        [roundId]: {
          ...current,
          [field]: value,
          ...(field === 'notes' ? { notesEdited: true } : {})
        }
      }
    })
  }

  const updateRatingField = (roundId, field, value, fallbackRound) => {
    setRatingsByRound((prev) => {
      const current = prev[roundId] || buildInitialRating(fallbackRound)
      return {
        ...prev,
        [roundId]: {
          ...current,
          [field]: value
        }
      }
    })
  }

  const buildPayloadForRound = (round) => {
    const draft = draftsByRound[round.id] || buildInitialDraft(round)
    const isCodeRound = round.primitive === 'code' || round.primitive === 'modeling'
    const isReviewRound = round.primitive === 'review'
    const files = isCodeRound ? { [draft.fileName]: draft.code } : {}
    const payload = {
      files,
      language: draft.language,
      ...draftNotesPayload(draft)
    }
    if (isReviewRound) {
      payload.reviewComments = Array.isArray(draft.reviewComments) ? draft.reviewComments : []
    }
    if (round.primitive === 'design') {
      payload.sections = draft.sections || {}
    }
    return payload
  }

  const updateReviewComment = (roundId, index, field, value, fallbackRound) => {
    setDraftsByRound((prev) => {
      const current = prev[roundId] || buildInitialDraft(fallbackRound)
      const comments = Array.isArray(current.reviewComments) ? current.reviewComments.slice() : []
      const existing = comments[index] || { line: 1, severity: 'medium', comment: '' }
      comments[index] = { ...existing, [field]: value }
      return { ...prev, [roundId]: { ...current, reviewComments: comments } }
    })
  }

  const addReviewComment = (roundId, fallbackRound) => {
    setDraftsByRound((prev) => {
      const current = prev[roundId] || buildInitialDraft(fallbackRound)
      const comments = Array.isArray(current.reviewComments) ? current.reviewComments.slice() : []
      comments.push({ line: 1, severity: 'medium', comment: '' })
      return { ...prev, [roundId]: { ...current, reviewComments: comments } }
    })
  }

  const removeReviewComment = (roundId, index, fallbackRound) => {
    setDraftsByRound((prev) => {
      const current = prev[roundId] || buildInitialDraft(fallbackRound)
      const comments = Array.isArray(current.reviewComments) ? current.reviewComments.slice() : []
      comments.splice(index, 1)
      return { ...prev, [roundId]: { ...current, reviewComments: comments } }
    })
  }

  const updateSectionField = (roundId, name, value, fallbackRound) => {
    setDraftsByRound((prev) => {
      const current = prev[roundId] || buildInitialDraft(fallbackRound)
      const sections = { ...(current.sections || {}), [name]: value }
      return { ...prev, [roundId]: { ...current, sections } }
    })
  }

  const refreshCredentialReadiness = async (err, id) => {
    if (err.code !== 'llm_credential_unavailable') return
    clearCredentialReadiness(id)
    await refreshSessionFromServer(id)
  }

  const handleSendAssistant = async (round) => {
    if (!session || !round || busyAction) return
    const message = assistantInput.trim()
    if (!message) return
    setBusyAction(`assistant-${round.id}`)
    setErrorMessage('')
    try {
      // The request id makes a retry idempotent: the server will not create a second turn.
      const requestId = `${round.id}-${Date.now()}-${Math.random().toString(36).slice(2)}`
      const data = await sendAssistantMessage(session.id, round.id, { message, requestId })
      if (!mountedRef.current) return
      setAssistantByRound((prev) => ({ ...prev, [round.id]: (data && data.turns) || [] }))
      setAssistantInput('')
    } catch (err) {
      if (!mountedRef.current) return
      await refreshCredentialReadiness(err, session.id)
      if (mountedRef.current) setErrorMessage(err.message || 'Assistant request failed.')
    } finally {
      if (mountedRef.current) setBusyAction('')
    }
  }

  const handleAssistantDecision = async (round, turnId, decision) => {
    if (!session || !round || busyAction) return
    setBusyAction(`decision-${round.id}`)
    setErrorMessage('')
    try {
      await recordAssistantDecision(session.id, round.id, { turnId, decision })
      if (!mountedRef.current) return
      setStatusMessage(`Recorded: ${decision}`)
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(err.message || 'Failed to record decision.')
    } finally {
      if (mountedRef.current) setBusyAction('')
    }
  }

  const handleStartRound = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`start-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await startRound(session.id, round.id)
      if (!mountedRef.current) return
      if (data && data.session) {
        applySession(data.session, false)
        setStatusMessage(`Started round: ${round.title}`)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(err.message || 'Failed to start round.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleSaveDraft = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`draft-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const payload = buildPayloadForRound(round)
      const data = await saveDraft(session.id, round.id, payload)
      if (!mountedRef.current) return
      if (data && data.session) {
        applySession(data.session, false)
        setStatusMessage('Draft saved.')
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(err.message || 'Failed to save draft.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleLoadSample = (round, sampleIndex, sample, confirmOverwrite = false) => {
    if (!round) return
    const currentStdin = stdinByRound[round.id] || ''
    const resolution = resolveSampleLoad({
      currentStdin,
      sample,
      sampleIndex,
      confirmOverwrite
    })
    if (resolution.needsConfirmation) {
      setPendingSampleOverwriteByRound((prev) => ({ ...prev, [round.id]: resolution.pendingIndex }))
      return
    }
    if (resolution.nextStdin !== currentStdin) {
      markRoundRunStale(round.id)
    }
    setStdinByRound((prev) => ({ ...prev, [round.id]: resolution.nextStdin }))
    setPendingSampleOverwriteByRound((prev) => ({ ...prev, [round.id]: null }))
  }

  const handleRunRound = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`run-${round.id}`)
    setRunStateByRound((prev) => ({
      ...prev,
      [round.id]: beginRun(prev[round.id])
    }))
    setErrorMessage('')
    setStatusMessage('')
    try {
      const payload = { ...buildPayloadForRound(round), stdin: stdinByRound[round.id] || '' }
      const data = await runRound(session.id, round.id, payload)
      if (!mountedRef.current) return
      const result = data && data.result ? data.result : null
      setRunStateByRound((prev) => ({
        ...prev,
        [round.id]: completeRun(prev[round.id], result)
      }))
      // Run saves the submitted draft before starting the sandbox. Refresh that
      // snapshot without replacing edits made while the program was running.
      await refreshSessionFromServer(session.id)
    } catch (err) {
      if (!mountedRef.current) return
      setRunStateByRound((prev) => ({
        ...prev,
        [round.id]: failRun(prev[round.id])
      }))
      setErrorMessage(err.message || 'Failed to run code.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleFinishRound = async (round) => {
    if (!session || !round || busyAction) return
    setPendingFinishRoundId(null)
    setBusyAction(`finish-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const payload = buildPayloadForRound(round)
      const data = await finishRound(session.id, round.id, payload)
      if (!mountedRef.current) return
      if (data && data.session) {
        applySession(data.session, false)
        setStatusMessage(`Finished round: ${round.title}`)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(err.message || 'Failed to finish round.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleToggleDictation = (round) => {
    if (!round || !speechSupported) return
    const Recognition = window.SpeechRecognition || window.webkitSpeechRecognition

    if (listeningByRound[round.id]) {
      if (recognitionRef.current) {
        try { recognitionRef.current.stop() } catch (err) { /* already stopped */ }
      }
      setListeningByRound((prev) => ({ ...prev, [round.id]: false }))
      return
    }

    const recognition = new Recognition()
    recognition.continuous = true
    recognition.interimResults = false
    recognition.lang = 'en-US'

    recognition.onresult = (event) => {
      let spoken = ''
      for (let i = event.resultIndex; i < event.results.length; i += 1) {
        if (event.results[i].isFinal) {
          spoken += event.results[i][0].transcript + ' '
        }
      }
      if (!spoken.trim()) return
      // Append into the same notes field the candidate can edit, so speech and typing
      // produce one record rather than two that can drift apart.
      setDraftsByRound((prev) => {
        const current = prev[round.id] || buildInitialDraft(round)
        const prefix = current.notes && current.notes.trim() ? current.notes.replace(/\s*$/, ' ') : ''
        return { ...prev, [round.id]: { ...current, notes: prefix + spoken.trim(), notesEdited: true } }
      })
    }
    recognition.onerror = (event) => {
      setErrorMessage(`Dictation stopped: ${event.error || 'unknown error'}`)
      setListeningByRound((prev) => ({ ...prev, [round.id]: false }))
    }
    recognition.onend = () => {
      setListeningByRound((prev) => ({ ...prev, [round.id]: false }))
    }

    recognitionRef.current = recognition
    try {
      recognition.start()
      setListeningByRound((prev) => ({ ...prev, [round.id]: true }))
    } catch (err) {
      setErrorMessage('Could not start dictation.')
    }
  }

  const handleNotesSummary = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`summary-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await summarizeNotes(session.id, round.id)
      if (!mountedRef.current) return
      if (data && data.session) {
        applySession(data.session, false)
      }
      const summary = data && data.notesSummary
      if (summary && summary.status === 'error') {
        setErrorMessage(`${summary.summary || 'The summary is unavailable.'}${data.kept ? ' The previous summary was kept.' : ''}`)
      } else {
        setStatusMessage('Notes summarised for the reviewer.')
      }
    } catch (err) {
      if (!mountedRef.current) return
      await refreshCredentialReadiness(err, session.id)
      if (mountedRef.current) setErrorMessage(err.message || 'Failed to summarise notes.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleSubmitRating = async (round) => {
    if (!session || !round || busyAction) return
    const form = ratingsByRound[round.id] || buildInitialRating(round)
    const validation = validateRatingForm(form)
    if (!validation.valid) {
      setErrorMessage(validation.error)
      return
    }
    setBusyAction(`rating-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const payload = {
        roundId: round.id,
        dimensions: {
          outcome: clampScore(form.outcome),
          reasoning: clampScore(form.reasoning),
          verification: clampScore(form.verification)
        },
        notes: form.notes || '',
      }
      const data = await submitRating(session.id, payload)
      if (!mountedRef.current) return
      if (data && data.session) {
        applySession(data.session, false)
        setStatusMessage(`Saved rating for ${round.title}.`)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to save rating.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleLLMReview = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`llm-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await generateLLMReview(session.id, round.id)
      if (!mountedRef.current) return
      if (data && data.session) {
        applySession(data.session, false)
      }
      const review = data && data.llmReview
      if (review && review.status === 'error') {
        setErrorMessage(`${review.notes || 'The LLM review is unavailable.'}${data.kept ? ' The previous review was kept.' : ''}`)
      } else {
        setStatusMessage('LLM review generated. It scores the round until a human review exists.')
      }
    } catch (err) {
      if (!mountedRef.current) return
      await refreshCredentialReadiness(err, session.id)
      if (mountedRef.current) setErrorMessage(formatApiError(err, 'Failed to generate the LLM review.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleCopySessionId = async () => {
    if (!session || !session.id) return
    try {
      const copied = await copyInterviewId(globalThis.navigator?.clipboard, session.id)
      if (!mountedRef.current) return
      if (!copied) {
        setErrorMessage('Could not copy session ID automatically. Copy it from the header.')
        return
      }
      setCopiedSessionId(true)
      setStatusMessage('Session ID copied.')
      setTimeout(() => {
        if (mountedRef.current) setCopiedSessionId(false)
      }, 2000)
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage('Could not copy session ID automatically. Copy it from the header.')
    }
  }

  const handleLoadReport = async () => {
    if (!session || busyAction) return
    const isCurrentAccess = captureInterviewerAccess()
    setBusyAction('report')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await getReport(session.id)
      if (!mountedRef.current || !isCurrentAccess()) return
      if (data && data.report) {
        setReport(data.report)
        setShowReport(true)
      }
    } catch (err) {
      if (!mountedRef.current) return
      if (isCurrentAccess()) setErrorMessage(formatApiError(err, 'Failed to load report.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handlePublishReport = async () => {
    if (!session || busyAction) return
    const isCurrentAccess = captureInterviewerAccess()
    setBusyAction('publish')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await publishReport(session.id)
      if (!mountedRef.current || !isCurrentAccess()) return
      if (data && data.report) {
        setReport(data.report)
        setShowReport(true)
        setStatusMessage('Report published.')
      }
    } catch (err) {
      if (!mountedRef.current) return
      if (isCurrentAccess()) setErrorMessage(formatApiError(err, 'Failed to publish report.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const badgeStyle = (status) => {
    let bg = isDarkMode ? '#334155' : '#E5E7EB'
    let color = theme.textSecondary
    if (status === 'active') {
      bg = isDarkMode ? 'rgba(59, 130, 246, 0.25)' : '#DBEAFE'
      color = theme.primary
    } else if (status === 'frozen' || status === 'accepted') {
      bg = isDarkMode ? 'rgba(16, 185, 129, 0.2)' : '#D1FAE5'
      color = theme.success
    } else if (status === 'error' || status === 'rejected') {
      bg = isDarkMode ? 'rgba(239, 68, 68, 0.2)' : '#FEE2E2'
      color = theme.error
    } else if (status === 'draft' || status === 'edited') {
      bg = isDarkMode ? 'rgba(251, 191, 36, 0.2)' : '#FEF3C7'
      color = theme.warning
    }
    return {
      display: 'inline-block',
      padding: '2px 8px',
      borderRadius: '9999px',
      fontSize: '11px',
      fontWeight: '600',
      textTransform: 'uppercase',
      backgroundColor: bg,
      color
    }
  }

  const buttonStyle = (variant, disabled) => {
    const isPrimary = variant === 'primary'
    const isDanger = variant === 'danger'
    let backgroundColor = isDarkMode ? '#334155' : '#E5E7EB'
    let color = theme.text
    if (isPrimary) {
      backgroundColor = theme.primary
      color = '#FFFFFF'
    } else if (isDanger) {
      backgroundColor = theme.error
      color = '#FFFFFF'
    }
    if (disabled) {
      backgroundColor = isDarkMode ? '#1E293B' : '#D1D5DB'
      color = theme.textSecondary
    }
    return {
      padding: '8px 14px',
      borderRadius: '6px',
      border: 'none',
      backgroundColor,
      color,
      fontSize: '13px',
      fontWeight: '600',
      cursor: disabled ? 'not-allowed' : 'pointer'
    }
  }

  const inputStyle = {
    width: '100%',
    boxSizing: 'border-box',
    padding: '8px 10px',
    borderRadius: '6px',
    border: `1px solid ${theme.border}`,
    backgroundColor: theme.background,
    color: theme.text,
    fontSize: '13px',
    fontFamily: 'inherit'
  }

  const handlePairBrowser = async (code) => {
    setLlmBusy(true)
    setErrorMessage('')
    try {
      await pairInterviewer(code)
      if (!mountedRef.current) return
      await refreshInterviewerAccess()
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to pair browser.'))
    } finally {
      if (mountedRef.current) setLlmBusy(false)
    }
  }

  const handleSignOutBrowser = async () => {
    setLlmBusy(true)
    setErrorMessage('')
    setProviderKey('')
    try {
      await signOutInterviewer()
      if (!mountedRef.current) return
      setReport(null)
      setShowReport(false)
      setLlmConfig((prev) => prev && { ...prev, interviewerAuthorized: false, temporaryKeysAllowed: false })
      setPools([])
      setSelectedPoolId('')
      setResearchPreview(null)
      await refreshInterviewerAccess()
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to sign out.'))
    } finally {
      if (mountedRef.current) setLlmBusy(false)
    }
  }

  const renderInterviewerAccess = () => {
    if (llmConfig?.interviewerAccessMode === 'local-pairing') {
      return (
        <LocalPairing
          authorized={Boolean(llmConfig.interviewerAuthorized)}
          busy={llmBusy || poolBusy || Boolean(busyAction)}
          onPair={handlePairBrowser}
          onSignOut={handleSignOutBrowser}
          theme={theme}
          inputStyle={inputStyle}
          buttonStyle={buttonStyle}
        />
      )
    }
    return (
      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
        <label htmlFor="cq-interviewer-token" style={{ fontSize: '12px', color: theme.textSecondary }}>
          Interviewer token
        </label>
        <input
          id="cq-interviewer-token"
          type="password"
          value={interviewerToken}
          onChange={(e) => handleInterviewerTokenChange(e.target.value)}
          placeholder="Interviewer token"
          autoComplete="off"
          style={{ ...inputStyle, width: '170px' }}
        />
        <button
          type="button"
          onClick={refreshInterviewerAccess}
          disabled={llmBusy || poolBusy || Boolean(busyAction)}
          style={buttonStyle('secondary', llmBusy || poolBusy || Boolean(busyAction))}
        >
          {llmBusy ? 'Checking...' : 'Check access'}
        </button>
      </div>
    )
  }

  const renderModelPicker = (selection, onChange, disabled) => {
    const provider = providers.find((p) => p.id === selection.provider)
    return (
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(170px, 1fr))', gap: '8px' }}>
        <label style={{ fontSize: '12px', color: theme.textSecondary }}>
          LLM provider
          <select
            value={selection.provider}
            onChange={(e) => {
              const next = providers.find((p) => p.id === e.target.value)
              if (next?.models?.length) onChange(next.id, next.models[0].id)
            }}
            disabled={disabled}
            style={inputStyle}
          >
            {providers.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
          </select>
        </label>
        <label style={{ fontSize: '12px', color: theme.textSecondary }}>
          LLM model
          <select
            value={selection.model}
            onChange={(e) => onChange(selection.provider, e.target.value)}
            disabled={disabled}
            style={inputStyle}
          >
            {(provider?.models || []).map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
          </select>
        </label>
      </div>
    )
  }

  const renderProviderKey = (disabled) => (
    <label style={{ display: 'block', fontSize: '12px', color: theme.textSecondary }}>
      Provider API key (optional)
      <input
        type="password"
        value={providerKey}
        onChange={(e) => setProviderKey(e.target.value)}
        autoComplete="off"
        spellCheck={false}
        maxLength={512}
        placeholder="Enter a temporary provider API key"
        disabled={disabled}
        style={inputStyle}
      />
    </label>
  )

  const renderOpenSessionForm = () => {
    const disabled = !existingSessionId.trim() || poolBusy || llmBusy || Boolean(busyAction)
    return (
      <form onSubmit={handleOpenSession} style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'end', gap: '8px', marginTop: '8px' }}>
        <label style={{ flex: '1 1 200px' }}>
          Session ID
          <input
            ref={existingSessionInputRef}
            type="text"
            value={existingSessionId}
            onChange={(e) => setExistingSessionId(e.target.value)}
            placeholder="Session ID from the interview header"
            style={inputStyle}
          />
        </label>
        <button type="submit" disabled={disabled} style={buttonStyle('secondary', disabled)}>
          {busyAction === 'open' ? 'Opening...' : 'Open session'}
        </button>
      </form>
    )
  }

  if (!session && initialIntent === 'resume') {
    return (
      <main style={{ maxWidth: '600px', margin: '0 auto', padding: '24px' }}>
        <h1 style={{ margin: '0 0 8px', fontSize: '24px', fontWeight: '700' }}>Open an existing interview</h1>
        <p style={{ margin: '0 0 16px', color: theme.textSecondary, fontSize: '14px' }}>
          Enter the session ID shown in the interview header.
        </p>
        {errorMessage && <p role="alert" style={{ color: theme.error }}>{errorMessage}</p>}
        {renderOpenSessionForm()}
        <p style={{ marginTop: '16px', fontSize: '14px' }}>
          <a href="#interview" style={{ color: theme.text, textDecoration: 'underline' }}>Start a new interview instead</a>
        </p>
      </main>
    )
  }

  // Track picker (no active session)
  if (!session) {
    const trackList = Array.isArray(tracks) ? tracks : []
    const usablePools = filterUsablePools(pools, selectedTrackId, pilotAvailability)
    const selectedUsablePool = usablePools.find((pool) => pool.id === selectedPoolId)
    const poolActionsDisabled = !canConfigureLLM || poolBusy || llmBusy || researchBusy || Boolean(busyAction)
    return (
      <div style={{
        padding: '24px',
        backgroundColor: theme.background,
        color: theme.text,
        minHeight: '100%',
        fontFamily: 'system-ui, -apple-system, sans-serif'
      }}>
        <div style={{ maxWidth: '860px', margin: '0 auto' }}>
          <h2 style={{ margin: '0 0 6px 0', fontSize: '20px', fontWeight: '700' }}>
            Interview Session
          </h2>
          <p style={{ margin: '0 0 20px 0', fontSize: '13px', color: theme.textSecondary }}>
            Choose a track and create a session with built-in questions. The timer starts only when you select Start Round.
          </p>
          {statusMessage && (
            <p role="status" style={{ fontSize: '13px', color: theme.success }}>{statusMessage}</p>
          )}

          {errorMessage && (
            <div style={{
              padding: '10px 14px',
              marginBottom: '16px',
              borderRadius: '6px',
              border: `1px solid ${theme.error}`,
              backgroundColor: isDarkMode ? 'rgba(248, 113, 113, 0.12)' : '#FEF2F2',
              color: theme.error,
              fontSize: '13px',
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              gap: '12px'
            }}>
              <span>{errorMessage}</span>
              <button
                type="button"
                onClick={() => { loadTrackList(); refreshInterviewerAccess() }}
                disabled={llmBusy}
                style={buttonStyle('secondary', llmBusy)}
              >
                Retry
              </button>
            </div>
          )}

          {tracksLoading ? (
            <div style={{ padding: '24px', color: theme.textSecondary, fontSize: '14px' }}>
              Loading interview tracks...
            </div>
          ) : trackList.length === 0 ? (
            <div style={{
              padding: '24px',
              border: `1px solid ${theme.border}`,
              borderRadius: '8px',
              backgroundColor: theme.surface,
              color: theme.textSecondary,
              fontSize: '14px'
            }}>
              No interview tracks available.
            </div>
          ) : (
            <div>
              <TrackCardList
                tracks={trackList}
                selectedTrackId={selectedTrackId}
                isDarkMode={isDarkMode}
                disabled={poolBusy}
                onSelectTrack={(trackId) => {
                  if (poolBusy) return
                  const nextPilotAvailability = codingPilotAvailability(trackId, llmConfig)
                  const poolResolution = resolvePoolSelection(selectedPoolId, pools, trackId, nextPilotAvailability)
                  if (selectedPoolId && !poolResolution.valid) {
                    setSelectedPoolId('')
                    setStatusMessage(poolResolution.reason)
                  }
                  setSelectedTrackId(trackId)
                }}
                theme={theme}
              />

              <div style={{
                padding: '16px',
                borderRadius: '8px',
                border: `1px solid ${theme.border}`,
                backgroundColor: theme.surface,
                display: 'flex',
                flexWrap: 'wrap',
                alignItems: 'flex-end',
                gap: '12px'
              }}>
                <div style={{ flex: '1 1 240px' }}>
                  <label htmlFor="interview-candidate-label" style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '6px', color: theme.textSecondary }}>
                    Candidate label (optional)
                  </label>
                  <input
                    id="interview-candidate-label"
                    type="text"
                    value={candidateLabel}
                    onChange={(e) => setCandidateLabel(e.target.value)}
                    placeholder="e.g. Candidate A"
                    style={inputStyle}
                  />
                </div>
                {selectedTrackId && (
                  <button
                    type="button"
                    onClick={handleStartSession}
                    disabled={poolBusy || llmBusy || Boolean(busyAction)}
                    style={buttonStyle('primary', poolBusy || llmBusy || Boolean(busyAction))}
                  >
                    {busyAction === 'create' ? 'Creating...' : 'Create session'}
                  </button>
                )}
                <p style={{ flexBasis: '100%', margin: 0, color: theme.textSecondary, fontSize: '12px' }}>
                  Question source: {selectedPoolId ? (selectedUsablePool ? selectedUsablePool.label : 'Selected pool unavailable') : 'Built-in questions'}
                </p>
              </div>
            </div>
          )}

          <details style={{ marginTop: '16px', fontSize: '13px', color: theme.textSecondary }}>
            <summary style={{ cursor: 'pointer', fontWeight: '600', color: theme.text, marginBottom: '10px' }}>
              Optional: Pairing, Question Pools, and AI Setup
            </summary>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px', marginTop: '8px' }}>
              {(!llmConfig || llmConfig.interviewerTokenRequired) && renderInterviewerAccess()}
              {/* Question pool: generate once from the same form fields as the practice
                  generator, then draw a random set per session. */}
          {!session && (
            <div style={{
              padding: '16px',
              borderRadius: '8px',
              border: `1px solid ${theme.border}`,
              backgroundColor: theme.surface,
              display: 'flex',
              flexDirection: 'column',
              gap: '12px'
            }}>
              <div>
                <div style={{ fontSize: '15px', fontWeight: '700', marginBottom: '4px' }}>Question Pool</div>
                <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                  Standard pools vary open-ended rounds and keep the existing fixture-backed coding questions.
                </div>
              </div>
              {providers.length > 0 && renderModelPicker(llmSelection, selectSetupModel, !canConfigureLLM || llmBusy || poolBusy || researchBusy || Boolean(busyAction))}
              {renderProviderKey(!canEnterSetupKey || llmBusy || poolBusy || researchBusy || Boolean(busyAction))}
              <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                {canEnterSetupKey
                  ? 'Leave blank to use the server key. A key you enter is not saved and can be reused for this interview for up to 8 hours.'
                  : llmConfig?.interviewerTokenRequired
                    ? 'Temporary keys require interviewer authorization and HTTPS or a direct localhost connection. Some providers also require server configuration.'
                    : 'To enter a temporary key, configure CQ_INTERVIEWER_TOKEN on the server. Server-configured keys still work in practice mode.'}
                {selectedProvider?.configured === false && ' The selected provider has no server key configured.'}
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(160px, 1fr))', gap: '10px' }}>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>Company</label>
                  <input
                    type="text"
                    value={poolForm.company}
                    onChange={(e) => setPoolForm({ ...poolForm, company: e.target.value })}
                    placeholder="e.g. Canva"
                    style={inputStyle}
                  />
                </div>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>Role</label>
                  <input
                    type="text"
                    value={poolForm.role}
                    onChange={(e) => setPoolForm({ ...poolForm, role: e.target.value })}
                    placeholder="e.g. ML Engineer"
                    style={inputStyle}
                  />
                </div>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>Level</label>
                  <input
                    type="text"
                    value={poolForm.level}
                    onChange={(e) => setPoolForm({ ...poolForm, level: e.target.value })}
                    placeholder="e.g. Senior"
                    style={inputStyle}
                  />
                </div>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>Questions</label>
                  <input
                    type="number"
                    min={1}
                    max={20}
                    value={poolForm.count}
                    onChange={(e) => setPoolForm({ ...poolForm, count: e.target.value })}
                    style={inputStyle}
                  />
                </div>
              </div>

              <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
                <button
                  type="button"
                  onClick={() => handleCreatePool()}
                  disabled={poolActionsDisabled || !llmSelection.model}
                  style={buttonStyle('primary', poolActionsDisabled || !llmSelection.model)}
                >
                  {poolBusy ? 'Generating...' : 'Generate pool'}
                </button>
                <button
                  type="button"
                  onClick={loadPools}
                  disabled={!canConfigureLLM || poolBusy || llmBusy || Boolean(busyAction)}
                  style={buttonStyle('secondary', !canConfigureLLM || poolBusy || llmBusy || Boolean(busyAction))}
                >
                  Refresh list
                </button>
                {usablePools.length > 0 && (
                  <select
                    aria-label="Question pool"
                    value={selectedPoolId}
                    onChange={(e) => selectQuestionPool(e.target.value)}
                    disabled={llmBusy || poolBusy || Boolean(busyAction)}
                    style={{ ...inputStyle, maxWidth: '320px' }}
                  >
                    <option value="">No pool (static questions)</option>
                    {usablePools.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.label} {p.kind === 'verified-coding-pilot' ? '(verified coding pilot)' : `(${p.count})`}
                      </option>
                    ))}
                  </select>
                )}
              </div>

              {usablePools.length === 0 && (
                <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                  No pools available. You can start with static questions or generate a pool when inference is configured.
                </div>
              )}
              <VerifiedCodingPilot
                track={selectedTrackId}
                availability={pilotAvailability}
                modelReady={setupModelReady}
                busy={poolActionsDisabled}
                onGenerate={() => handleCreatePool(true)}
                theme={theme}
                buttonStyle={buttonStyle}
              />
            </div>
          )}
          {!session && (
            <ResearchQuestionDraft
              theme={theme}
              inputStyle={inputStyle}
              buttonStyle={buttonStyle}
              canConfigureLLM={canConfigureLLM}
              interviewerAuthRequired={Boolean(llmConfig?.interviewerTokenRequired)}
              searchConfigured={Boolean(llmConfig?.researchSearchConfigured)}
              modelReady={setupModelReady}
              researchForm={researchForm}
              onChangeForm={setResearchForm}
              onGenerate={handleGenerateResearchDraft}
              onClear={() => setResearchPreview(null)}
              busy={researchBusy}
              disabled={llmBusy || poolBusy || Boolean(busyAction)}
              preview={researchPreview}
            />
          )}
            </div>
          </details>
          <details style={{ marginTop: '16px', fontSize: '13px', color: theme.textSecondary }}>
            <summary>Open an existing interview</summary>
            {renderOpenSessionForm()}
          </details>
        </div>
      </div>
    )
  }

  // View 2: Active Session
  const rounds = Array.isArray(session.rounds) ? session.rounds : []
  const selectedRound = rounds.find((r) => r && r.id === selectedRoundId) || (rounds.length > 0 ? rounds[0] : null)
  const allFrozen = rounds.length > 0 && rounds.every((r) => r && r.status === 'frozen')
  const activeLLM = {
    provider: session.llmProvider || llmSelection.provider,
    model: session.llmModel || llmSelection.model
  }
  const canManageSessionKey = canUseTemporaryKey && session.llmCredentialMode === 'temporary' && session.status !== 'published'

  const renderRoundWorkspace = (round) => {
    if (!round) {
      return (
        <div style={{ padding: '24px', color: theme.textSecondary, fontSize: '14px' }}>
          No rounds found in this session.
        </div>
      )
    }

    const draft = draftsByRound[round.id] || buildInitialDraft(round)
    const runState = runStateByRound[round.id] || createRunState()
    const draftStatus = formatDraftStatus(draft, round)
    const frozenSnapshot = extractRoundSnapshot(round)
    const ratingForm = ratingsByRound[round.id] || buildInitialRating(round)
    const isCodeOrModeling = round.primitive === 'code' || round.primitive === 'modeling'
    const isDesign = round.primitive === 'design'
    const isReview = round.primitive === 'review'
    const assistantTurns = Array.isArray(assistantByRound[round.id])
      ? assistantByRound[round.id]
      : (session && Array.isArray(session.assistantTurns)
        ? session.assistantTurns.filter((t) => t.roundId === round.id)
        : [])
    const rubricItems = Array.isArray(round.rubric) ? round.rubric : []
    const remSeconds = typeof remainingByRound[round.id] === 'number'
      ? remainingByRound[round.id]
      : Math.max(0, Math.floor(round.remainingSeconds || 0))
    const isTimeUp = round.status === 'active' && remSeconds === 0
    const isBusy = Boolean(busyAction)

    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
        {/* Round Header */}
        <div style={{
          padding: '16px',
          borderRadius: '8px',
          border: `1px solid ${theme.border}`,
          backgroundColor: theme.surface
        }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '8px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '10px', flexWrap: 'wrap' }}>
              <h3 style={{ margin: 0, fontSize: '17px', fontWeight: '700' }}>{round.title}</h3>
              {round.verifiedCodingPilot && <span style={badgeStyle('complete')}>Auto-graded pilot</span>}
              <span style={badgeStyle(round.status)}>{round.status}</span>
            </div>
            {round.status === 'active' && (
              <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                <span style={{
                  fontFamily: 'monospace',
                  fontSize: '15px',
                  fontWeight: '700',
                  color: isTimeUp ? theme.error : theme.primary
                }}>
                  {isTimeUp ? 'Time is up' : formatSeconds(remSeconds)}
                </span>
                {isTimeUp && (
                  <button
                    type="button"
                    onClick={() => setPendingFinishRoundId(round.id)}
                    disabled={isBusy}
                    style={buttonStyle('danger', isBusy)}
                  >
                    {busyAction === `finish-${round.id}` ? 'Finishing...' : 'Finish'}
                  </button>
                )}
              </div>
            )}
          </div>

          <div style={{ display: 'flex', gap: '16px', flexWrap: 'wrap', fontSize: '12px', color: theme.textSecondary, marginBottom: '12px' }}>
            <span>Primitive: {round.primitive}</span>
            <span>Duration: {round.durationMinutes || 0} min</span>
            <span>Weight: {round.weight || 0}</span>
            {round.aiPolicy && <span>AI Policy: {round.aiPolicy}</span>}
          </div>

          {round.statement && (
            <div style={{
              padding: '12px',
              borderRadius: '6px',
              backgroundColor: theme.background,
              border: `1px solid ${theme.border}`,
              fontSize: '13px',
              lineHeight: '1.5'
            }}>
              {splitMathBlocks(round.statement).map((part, idx) => (
                part.kind === 'math' ? (
                  <MathBlock key={`stmt-math-${round.id}-${idx}`} tex={part.value} theme={theme} />
                ) : part.kind === 'code' ? (
                  <pre
                    key={`stmt-code-${round.id}-${idx}`}
                    style={{
                      margin: '8px 0',
                      padding: '8px',
                      borderRadius: '4px',
                      backgroundColor: theme.codeBackground,
                      color: theme.text,
                      fontFamily: '"SF Mono", Monaco, Consolas, monospace',
                      fontSize: '12px',
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word'
                    }}
                  >
                    {part.value}
                  </pre>
                ) : (
                  <span key={`stmt-text-${round.id}-${idx}`} style={{ whiteSpace: 'pre-wrap' }}>{part.value}</span>
                )
              ))}
            </div>
          )}

          {rubricItems.length > 0 && (
            <div style={{ marginTop: '12px' }}>
              <div style={{ fontSize: '12px', fontWeight: '600', color: theme.textSecondary, marginBottom: '4px' }}>
                Rubric
              </div>
              <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '12px', color: theme.textSecondary }}>
                {rubricItems.map((item, idx) => (
                  <li key={`${round.id}-rubric-${idx}`}>{item}</li>
                ))}
              </ul>
            </div>
          )}
        </div>

        {/* Pending State */}
        {round.status === 'pending' && (
          <div style={{
            padding: '20px',
            borderRadius: '8px',
            border: `1px solid ${theme.border}`,
            backgroundColor: theme.surface,
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            gap: '12px'
          }}>
            <span style={{ fontSize: '13px', color: theme.textSecondary }}>
              This round has not started yet. Starting it will begin the server-owned timer.
            </span>
            <button
              type="button"
              onClick={() => handleStartRound(round)}
              disabled={isBusy}
              style={buttonStyle('primary', isBusy)}
            >
              {busyAction === `start-${round.id}` ? 'Starting...' : 'Start Round'}
            </button>
          </div>
        )}

        {/* Active State */}
        {round.status === 'active' && (
          <div style={{
            padding: '16px',
            borderRadius: '8px',
            border: `1px solid ${theme.border}`,
            backgroundColor: theme.surface,
            display: 'flex',
            flexDirection: 'column',
            gap: '14px'
          }}>
            {isDesign && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                <div style={{
                  padding: '10px 12px',
                  borderRadius: '6px',
                  border: `1px solid ${theme.warning}`,
                  backgroundColor: isDarkMode ? 'rgba(251, 191, 36, 0.1)' : '#FFFBEB',
                  color: theme.warning,
                  fontSize: '12px'
                }}>
                  Note: The diagram canvas is out of scope for this round type in v1. Answer each section below.
                </div>
                {(Array.isArray(round.sections) ? round.sections : []).map((name) => (
                  <div key={`section-${round.id}-${name}`}>
                    <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '6px', color: theme.textSecondary }}>
                      {name}
                    </label>
                    <textarea
                      value={(draft.sections && draft.sections[name]) || ''}
                      onChange={(e) => updateSectionField(round.id, name, e.target.value, round)}
                      rows={4}
                      placeholder={`Answer: ${name}`}
                      style={{ ...inputStyle, lineHeight: '1.5', resize: 'vertical' }}
                    />
                  </div>
                ))}
              </div>
            )}

            {isReview && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
                <div style={{ fontSize: '12px', fontWeight: '600', color: theme.textSecondary }}>Fixed diff</div>
                <div style={{
                  maxHeight: '320px',
                  overflow: 'auto',
                  border: `1px solid ${theme.border}`,
                  borderRadius: '6px',
                  backgroundColor: theme.codeBackground
                }}>
                  {(Array.isArray(round.reviewLines) ? round.reviewLines : []).map((line, idx) => (
                    <div
                      key={`diff-${round.id}-${idx}`}
                      style={{
                        display: 'flex',
                        gap: '10px',
                        fontFamily: '"SF Mono", Monaco, Consolas, monospace',
                        fontSize: '12px',
                        padding: '1px 8px',
                        whiteSpace: 'pre'
                      }}
                    >
                      <span style={{ color: theme.textSecondary, width: '40px', textAlign: 'right', flexShrink: 0 }}>{idx + 1}</span>
                      <span style={{ color: line.startsWith('+') ? theme.success : (line.startsWith('-') ? theme.error : theme.text) }}>{line}</span>
                    </div>
                  ))}
                </div>

                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span style={{ fontSize: '12px', fontWeight: '600', color: theme.textSecondary }}>Findings</span>
                  <button
                    type="button"
                    onClick={() => addReviewComment(round.id, round)}
                    disabled={isBusy}
                    style={buttonStyle('secondary', isBusy)}
                  >
                    Add finding
                  </button>
                </div>

                {(Array.isArray(draft.reviewComments) ? draft.reviewComments : []).map((c, idx) => (
                  <div key={`comment-${round.id}-${idx}`} style={{ display: 'flex', gap: '8px', alignItems: 'flex-start', flexWrap: 'wrap' }}>
                    <input
                      type="number"
                      min="1"
                      max={Array.isArray(round.reviewLines) && round.reviewLines.length > 0 ? round.reviewLines.length : 1}
                      value={c.line}
                      onChange={(e) => updateReviewComment(round.id, idx, 'line', parseInt(e.target.value, 10) || 1, round)}
                      style={{ ...inputStyle, width: '80px' }}
                    />
                    <select
                      value={c.severity}
                      onChange={(e) => updateReviewComment(round.id, idx, 'severity', e.target.value, round)}
                      style={{ ...inputStyle, width: '120px' }}
                    >
                      <option value="low">low</option>
                      <option value="medium">medium</option>
                      <option value="high">high</option>
                    </select>
                    <input
                      type="text"
                      value={c.comment}
                      onChange={(e) => updateReviewComment(round.id, idx, 'comment', e.target.value, round)}
                      placeholder="What is wrong, and what should the author verify?"
                      style={{ ...inputStyle, flex: '1 1 240px' }}
                    />
                    <button
                      type="button"
                      onClick={() => removeReviewComment(round.id, idx, round)}
                      disabled={isBusy}
                      style={buttonStyle('danger', isBusy)}
                    >
                      Remove
                    </button>
                  </div>
                ))}
              </div>
            )}

            {isCodeOrModeling && (
              <div>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '6px', fontSize: '12px', color: theme.textSecondary, flexWrap: 'wrap', gap: '8px' }}>
                  <span>Language: <strong style={{ color: theme.text }}>{draft.language}</strong></span>
                  <span>File: <strong style={{ color: theme.text }}>{draft.fileName}</strong></span>
                  <div style={{ display: 'flex', gap: '4px' }}>
                    <button
                      type="button"
                      onClick={() => setUseScratchpad(false)}
                      style={{
                        ...buttonStyle(useScratchpad ? 'secondary' : 'primary', false),
                        padding: '4px 10px',
                        fontSize: '11px'
                      }}
                    >
                      Editor
                    </button>
                    <button
                      type="button"
                      onClick={() => setUseScratchpad(true)}
                      style={{
                        ...buttonStyle(useScratchpad ? 'primary' : 'secondary', false),
                        padding: '4px 10px',
                        fontSize: '11px'
                      }}
                    >
                      Scratchpad
                    </button>
                  </div>
                </div>
                {useScratchpad ? (
                  <textarea
                    value={draft.code}
                    onChange={(e) => updateDraftField(round.id, 'code', e.target.value, round)}
                    rows={14}
                    placeholder={`Write your ${draft.language} solution in ${draft.fileName}...`}
                    style={{
                      ...inputStyle,
                      fontFamily: '"SF Mono", Monaco, Consolas, monospace',
                      backgroundColor: theme.codeBackground,
                      lineHeight: '1.5',
                      resize: 'vertical'
                    }}
                  />
                ) : (
                  <div style={{ border: `1px solid ${theme.border}`, borderRadius: '6px', overflow: 'hidden' }}>
                    <Editor
                      height="420px"
                      language={monacoLanguage(draft.language)}
                      value={draft.code}
                      onChange={(value) => updateDraftField(round.id, 'code', value || '', round)}
                      theme={isDarkMode ? 'vs-dark' : 'light'}
                      options={{
                        minimap: { enabled: false },
                        fontSize: 14,
                        lineNumbers: 'on',
                        scrollBeyondLastLine: false,
                        automaticLayout: true,
                        tabSize: 2,
                        wordWrap: 'on',
                        fontFamily: '"SF Mono", Monaco, "Cascadia Code", Consolas, monospace',
                        lineHeight: 24,
                        padding: { top: 12, bottom: 12 },
                        readOnly: false,
                        quickSuggestions: true,
                        renderLineHighlight: 'all',
                        contextmenu: true
                      }}
                    />
                  </div>
                )}
              </div>
            )}

            <div>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '6px', gap: '8px', flexWrap: 'wrap' }}>
                <label style={{ fontSize: '12px', fontWeight: '600', color: theme.textSecondary }}>
                  Notes
                </label>
                {speechSupported ? (
                  <button
                    type="button"
                    onClick={() => handleToggleDictation(round)}
                    disabled={isBusy}
                    style={{
                      ...buttonStyle(listeningByRound[round.id] ? 'danger' : 'secondary', isBusy),
                      padding: '4px 10px',
                      fontSize: '11px'
                    }}
                    title="Dictate your notes instead of typing"
                  >
                    {listeningByRound[round.id] ? 'Stop dictation' : 'Dictate'}
                  </button>
                ) : (
                  <span style={{ fontSize: '11px', color: theme.textSecondary }}>
                    Dictation is not available in this browser
                  </span>
                )}
              </div>
              <textarea
                value={draft.notes}
                onChange={(e) => updateDraftField(round.id, 'notes', e.target.value, round)}
                rows={isCodeOrModeling ? 5 : 12}
                placeholder="Type, or dictate with the button above. Capture your reasoning, trade-offs and anything you are unsure about."
                style={{
                  ...inputStyle,
                  lineHeight: '1.5',
                  resize: 'vertical'
                }}
              />
            </div>

            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
              <div style={{ fontSize: '12px', color: draftStatus.dirty ? theme.warning : theme.textSecondary, fontWeight: draftStatus.dirty ? '600' : '400' }}>
                {draftStatus.label}
              </div>
              {isCodeOrModeling && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', flex: '1 1 320px' }}>
                  <label style={{ display: 'flex', flexDirection: 'column', gap: '4px', fontSize: '12px', color: theme.textSecondary }}>
                    Program input (stdin) for Run
                    <textarea
                      value={stdinByRound[round.id] || ''}
                      onChange={(e) => {
                        const value = e.target.value
                        markRoundRunStale(round.id)
                        setStdinByRound((prev) => ({ ...prev, [round.id]: value }))
                        setPendingSampleOverwriteByRound((prev) => (prev[round.id] != null ? { ...prev, [round.id]: null } : prev))
                      }}
                      rows={3}
                      spellCheck={false}
                      placeholder="Optional input passed to your program when you press Run"
                      style={{
                        fontFamily: 'monospace',
                        fontSize: '12px',
                        padding: '8px',
                        borderRadius: '6px',
                        border: `1px solid ${theme.border}`,
                        backgroundColor: theme.background,
                        color: theme.text,
                        resize: 'vertical'
                      }}
                    />
                  </label>
                  <VerifiedCodingExamples
                    round={round}
                    selectedIndex={selectedSampleByRound[round.id] || 0}
                    pendingOverwriteIndex={pendingSampleOverwriteByRound[round.id] ?? null}
                    busy={isBusy}
                    onSelectIndex={(idx) => {
                      setSelectedSampleByRound((prev) => ({ ...prev, [round.id]: idx }))
                      setPendingSampleOverwriteByRound((prev) => ({ ...prev, [round.id]: null }))
                    }}
                    onLoadSample={(idx, sample) => handleLoadSample(round, idx, sample, false)}
                    onConfirmOverwrite={(idx, sample) => handleLoadSample(round, idx, sample, true)}
                    onCancelOverwrite={() => setPendingSampleOverwriteByRound((prev) => ({ ...prev, [round.id]: null }))}
                    theme={theme}
                    buttonStyle={buttonStyle}
                  />
                </div>
              )}
              <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                <button
                  type="button"
                  onClick={() => handleSaveDraft(round)}
                  disabled={isBusy}
                  style={buttonStyle('secondary', isBusy)}
                >
                  {busyAction === `draft-${round.id}` ? 'Saving...' : 'Save draft'}
                </button>
                {isCodeOrModeling && (
                  <button
                    type="button"
                    onClick={() => handleRunRound(round)}
                    disabled={isBusy}
                    style={buttonStyle('primary', isBusy)}
                  >
                    {busyAction === `run-${round.id}` ? 'Running...' : 'Run'}
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => setPendingFinishRoundId(round.id)}
                  disabled={isBusy}
                  style={buttonStyle('danger', isBusy)}
                >
                  {busyAction === `finish-${round.id}` ? 'Finishing...' : 'Finish'}
                </button>
              </div>
            </div>

            {pendingFinishRoundId === round.id && (
              <FinishConfirmationBar
                roundTitle={round.title}
                busy={isBusy}
                onConfirm={() => handleFinishRound(round)}
                onCancel={() => setPendingFinishRoundId(null)}
                theme={theme}
                buttonStyle={buttonStyle}
              />
            )}

            {isCodeOrModeling && (
              <RunOutputCard
                runResult={runState.result}
                stale={runState.stale}
                theme={theme}
              />
            )}

            {round.aiPolicy === 'allowed' && (
              <div style={{ borderTop: `1px solid ${theme.border}`, paddingTop: '12px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
                  <span style={{ fontSize: '12px', fontWeight: '600', color: theme.textSecondary }}>Assistant (recorded)</span>
                  {round.defenseMinutes > 0 && (
                    <span style={{ fontSize: '11px', color: theme.textSecondary }}>
                      Closes {round.defenseMinutes} min before the deadline
                    </span>
                  )}
                </div>

                {assistantTurns.map((turn) => (
                  <div
                    key={turn.id}
                    style={{
                      padding: '8px 10px',
                      borderRadius: '6px',
                      backgroundColor: turn.role === 'assistant' ? theme.background : theme.codeBackground,
                      border: `1px solid ${turn.status === 'provider-error' ? theme.error : theme.border}`
                    }}
                  >
                    <div style={{ fontSize: '11px', color: theme.textSecondary, marginBottom: '4px' }}>
                      {turn.role}{turn.status === 'provider-error' ? ' (unavailable)' : ''}
                    </div>
                    <pre style={{ margin: 0, whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: '12px', color: theme.text, fontFamily: 'inherit' }}>
                      {turn.content}
                    </pre>
                    {turn.role === 'assistant' && turn.status === 'ok' && (
                      <div style={{ display: 'flex', gap: '8px', marginTop: '8px' }}>
                        <button
                          type="button"
                          onClick={() => handleAssistantDecision(round, turn.id, 'applied')}
                          disabled={isBusy}
                          style={buttonStyle('secondary', isBusy)}
                        >
                          Applied
                        </button>
                        <button
                          type="button"
                          onClick={() => handleAssistantDecision(round, turn.id, 'rejected')}
                          disabled={isBusy}
                          style={buttonStyle('secondary', isBusy)}
                        >
                          Rejected
                        </button>
                      </div>
                    )}
                  </div>
                ))}

                <div style={{ display: 'flex', gap: '8px' }}>
                  <input
                    type="text"
                    value={assistantInput}
                    onChange={(e) => setAssistantInput(e.target.value)}
                    placeholder={needsPairingForAssistant ? 'Pair your browser to use the assistant' : 'Ask the assistant...'}
                    disabled={needsPairingForAssistant}
                    style={{ ...inputStyle, flex: 1 }}
                  />
                  <button
                    type="button"
                    onClick={() => handleSendAssistant(round)}
                    disabled={needsPairingForAssistant || isBusy || !assistantInput.trim()}
                    style={buttonStyle('primary', needsPairingForAssistant || isBusy || !assistantInput.trim())}
                  >
                    {busyAction === `assistant-${round.id}` ? 'Sending...' : 'Send'}
                  </button>
                </div>
              </div>
            )}
          </div>
        )}

        {/* Frozen State */}
        {round.status === 'frozen' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
            <div style={{
              padding: '16px',
              borderRadius: '8px',
              border: `1px solid ${theme.border}`,
              backgroundColor: theme.surface,
              display: 'flex',
              flexDirection: 'column',
              gap: '10px'
            }}>
              <div style={{ fontSize: '13px', fontWeight: '600' }}>
                Frozen Artifact
              </div>
              <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                {round.frozenAt ? `Frozen at: ${round.frozenAt}` : 'Frozen'}
                {round.artifactHash ? ` | Hash: ${round.artifactHash.slice(0, 12)}` : ''}
              </div>

              {isCodeOrModeling && (
                <div>
                  <div style={{ fontSize: '12px', color: theme.textSecondary, marginBottom: '4px' }}>
                    Submitted File ({frozenSnapshot.fileName})
                  </div>
                  <pre style={{
                    margin: 0,
                    padding: '10px',
                    borderRadius: '6px',
                    border: `1px solid ${theme.border}`,
                    backgroundColor: theme.codeBackground,
                    fontFamily: '"SF Mono", Monaco, Consolas, monospace',
                    fontSize: '12px',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                    maxHeight: '240px',
                    overflowY: 'auto'
                  }}>
                    {frozenSnapshot.code || '(empty)'}
                  </pre>
                </div>
              )}

              <div>
                <div style={{ fontSize: '12px', color: theme.textSecondary, marginBottom: '4px' }}>
                  Submitted Notes
                </div>
                <div style={{
                  padding: '10px',
                  borderRadius: '6px',
                  border: `1px solid ${theme.border}`,
                  backgroundColor: theme.background,
                  fontSize: '13px',
                  whiteSpace: 'pre-wrap'
                }}>
                  {frozenSnapshot.notes || '(none)'}
                </div>
              </div>

              {round.judgeStatus === 'pending' && (
                <div style={{
                  padding: '10px',
                  borderRadius: '6px',
                  border: `1px solid ${theme.border}`,
                  backgroundColor: theme.background,
                  fontSize: '12px',
                  color: theme.textSecondary
                }}>
                  Automated grading in progress. The verdict appears here when the judge finishes.
                </div>
              )}
              {round.judgeStatus === 'error' && (
                <div style={{
                  padding: '10px',
                  borderRadius: '6px',
                  border: `1px solid ${theme.warning}`,
                  backgroundColor: theme.background,
                  fontSize: '12px',
                  color: theme.warning
                }}>
                  Automated grading failed because of an infrastructure error. It is not counted against the candidate; an interviewer can review the frozen artifact.
                </div>
              )}
              {round.verdict && (
                <div style={{
                  padding: '10px',
                  borderRadius: '6px',
                  border: `1px solid ${theme.border}`,
                  backgroundColor: theme.background,
                  fontSize: '12px'
                }}>
                  <div style={{ fontWeight: '700', marginBottom: '6px' }}>
                    Automated Grading (Judge Verdict): {round.verdict.verdict} ({round.verdict.passed || 0}/{round.verdict.total || 0} tests passed)
                  </div>
                  {Array.isArray(round.verdict.tests) && round.verdict.tests.length > 0 && (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                      {round.verdict.tests.map((t, idx) => (
                        <div key={`${round.id}-test-${t.name || idx}`} style={{ display: 'flex', justifyContent: 'space-between', color: theme.textSecondary }}>
                          <span>{t.name || `Test ${idx + 1}`}</span>
                          <span>{t.status} ({t.timeMs || 0} ms)</span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </div>

            {/* Reviewer-facing summary of the candidate's notes. */}
            <div style={{
              padding: '16px',
              borderRadius: '8px',
              border: `1px solid ${theme.border}`,
              backgroundColor: theme.background,
              display: 'flex',
              flexDirection: 'column',
              gap: '10px'
            }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
                <span style={{ fontSize: '14px', fontWeight: '700' }}>Notes Summary for the Reviewer</span>
                <button
                  type="button"
                  onClick={() => handleNotesSummary(round)}
                  disabled={isBusy || !frozenSnapshot.notes || !frozenSnapshot.notes.trim()}
                  style={buttonStyle('secondary', isBusy)}
                  title={!frozenSnapshot.notes || !frozenSnapshot.notes.trim() ? 'There are no notes to summarise' : 'Summarise the candidate notes'}
                >
                  {busyAction === `summary-${round.id}` ? 'Summarising...' : (round.notesSummary ? 'Regenerate summary' : 'Summarise notes')}
                </button>
              </div>

              <div style={{ fontSize: '11px', color: theme.textSecondary }}>
                Turns the candidate's own words into a short summary so a reviewer who was not present can skim it.
              </div>

              {!round.notesSummary && (
                <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                  No summary yet.
                </div>
              )}

              {round.notesSummary && (
                <>
                  <div style={{
                    padding: '10px',
                    borderRadius: '6px',
                    border: `1px solid ${round.notesSummary.status === 'error' ? theme.error : theme.border}`,
                    backgroundColor: theme.surface,
                    fontSize: '13px',
                    whiteSpace: 'pre-wrap',
                    lineHeight: '1.5'
                  }}>
                    {round.notesSummary.summary || '(empty)'}
                  </div>
                  <div style={{ fontSize: '11px', color: theme.textSecondary }}>
                    {round.notesSummary.provider}{round.notesSummary.model ? `/${round.notesSummary.model}` : ''}
                    {round.notesSummary.generatedAt ? ` at ${round.notesSummary.generatedAt}` : ''}
                  </div>
                </>
              )}
            </div>

            {/* LLM Interviewer Review: a first-class review, not a draft. */}
            <div style={{
              padding: '16px',
              borderRadius: '8px',
              border: `1px solid ${theme.border}`,
              backgroundColor: theme.background,
              display: 'flex',
              flexDirection: 'column',
              gap: '10px'
            }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px' }}>
                <span style={{ fontSize: '14px', fontWeight: '700' }}>AI Feedback (LLM Interviewer Review)</span>
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  {round.llmReview && (
                    <span style={badgeStyle(round.llmReview.status === 'error' ? 'error' : 'frozen')}>
                      {round.llmReview.status}
                    </span>
                  )}
                  <button
                    type="button"
                    onClick={() => handleLLMReview(round)}
                    disabled={isBusy}
                    style={buttonStyle('secondary', isBusy)}
                  >
                    {busyAction === `llm-${round.id}` ? 'Reviewing...' : (round.llmReview ? 'Regenerate review' : 'Generate review')}
                  </button>
                </div>
              </div>

              <div style={{ fontSize: '11px', color: theme.textSecondary }}>
                The LLM scores this round when no human has reviewed it yet. A human review below takes precedence.
              </div>

              {!round.llmReview && (
                <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                  No LLM review yet. Generating one sends the statement, the frozen artifact and the
                  automated verdict. Private test fixtures are never sent.
                </div>
              )}

              {round.llmReview && (
                <>
                  {round.llmReview.dimensions && (
                    <div style={{ display: 'flex', gap: '16px', fontSize: '13px', flexWrap: 'wrap' }}>
                      <span>Outcome: <strong>{round.llmReview.dimensions.outcome ?? '-'}</strong></span>
                      <span>Reasoning: <strong>{round.llmReview.dimensions.reasoning ?? '-'}</strong></span>
                      <span>Verification: <strong>{round.llmReview.dimensions.verification ?? '-'}</strong></span>
                      {(round.llmReview.provider || round.llmReview.model) && (
                        <span style={{ color: theme.textSecondary }}>
                          {round.llmReview.provider}{round.llmReview.model ? `/${round.llmReview.model}` : ''}
                        </span>
                      )}
                    </div>
                  )}
                  <div style={{
                    padding: '10px',
                    borderRadius: '6px',
                    border: `1px solid ${round.llmReview.status === 'error' ? theme.error : theme.border}`,
                    backgroundColor: theme.surface,
                    fontSize: '13px',
                    whiteSpace: 'pre-wrap',
                    lineHeight: '1.5'
                  }}>
                    {round.llmReview.notes || '(no notes)'}
                  </div>
                  {round.llmReview.generatedAt && (
                    <div style={{ fontSize: '11px', color: theme.textSecondary }}>
                      Generated at {round.llmReview.generatedAt}
                    </div>
                  )}
                </>
              )}
            </div>

            {/* Interviewer Rating Form */}
            <div style={{
              padding: '16px',
              borderRadius: '8px',
              border: `1px solid ${theme.border}`,
              backgroundColor: theme.surface,
              display: 'flex',
              flexDirection: 'column',
              gap: '12px'
            }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: '14px', fontWeight: '700' }}>Human Interviewer Rating (0-4)</span>
                {round.rating && round.rating.ratedAt && (
                  <span style={{ fontSize: '11px', color: theme.success }}>
                    Rated at {round.rating.ratedAt}
                  </span>
                )}
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: '10px' }}>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>
                    Outcome (0-4)
                  </label>
                  <input
                    type="number"
                    min={0}
                    max={4}
                    step={1}
                    placeholder="0-4"
                    value={ratingForm.outcome}
                    onChange={(e) => updateRatingField(round.id, 'outcome', e.target.value, round)}
                    style={inputStyle}
                  />
                </div>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>
                    Reasoning (0-4)
                  </label>
                  <input
                    type="number"
                    min={0}
                    max={4}
                    step={1}
                    placeholder="0-4"
                    value={ratingForm.reasoning}
                    onChange={(e) => updateRatingField(round.id, 'reasoning', e.target.value, round)}
                    style={inputStyle}
                  />
                </div>
                <div>
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>
                    Verification (0-4)
                  </label>
                  <input
                    type="number"
                    min={0}
                    max={4}
                    step={1}
                    placeholder="0-4"
                    value={ratingForm.verification}
                    onChange={(e) => updateRatingField(round.id, 'verification', e.target.value, round)}
                    style={inputStyle}
                  />
                </div>
              </div>

              <div>
                <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>
                  Interviewer Notes
                </label>
                <textarea
                  value={ratingForm.notes}
                  onChange={(e) => updateRatingField(round.id, 'notes', e.target.value, round)}
                  rows={3}
                  placeholder="Evidence and observations..."
                  style={{ ...inputStyle, resize: 'vertical' }}
                />
              </div>

              <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
                <button
                  type="button"
                  onClick={() => handleSubmitRating(round)}
                  disabled={isBusy}
                  style={buttonStyle('primary', isBusy)}
                >
                  {busyAction === `rating-${round.id}` ? 'Saving Rating...' : 'Save Rating'}
                </button>
              </div>
            </div>
          </div>
        )}
      </div>
    )
  }

  const renderReportView = () => (
    <InterviewReportView
      report={!canConfigureLLM && Array.isArray(report?.rounds) ? null : report}
      isDarkMode={isDarkMode}
      busyAction={busyAction}
      onLoadReport={handleLoadReport}
      onPublishReport={handlePublishReport}
      theme={theme}
      buttonStyle={buttonStyle}
    />
  )

  return (
    <div style={{
      padding: '16px 20px',
      backgroundColor: theme.background,
      color: theme.text,
      minHeight: '100%',
      fontFamily: 'system-ui, -apple-system, sans-serif'
    }}>
      {/* Session Header */}
      <div style={{
        display: 'flex',
        justifyContent: 'space-between',
        alignItems: 'center',
        flexWrap: 'wrap',
        gap: '12px',
        paddingBottom: '12px',
        marginBottom: '16px',
        borderBottom: `1px solid ${theme.border}`
      }}>
        <div>
          <div style={{ fontSize: '17px', fontWeight: '700' }}>
            {session.trackTitle || session.track}
            {session.candidateLabel ? ` (${session.candidateLabel})` : ''}
          </div>
          <div style={{ fontSize: '12px', color: theme.textSecondary, display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
            <span>Session ID: {session.id} | Status: {session.status}</span>
            <button
              type="button"
              onClick={handleCopySessionId}
              style={{ ...buttonStyle('secondary', false), padding: '3px 8px', fontSize: '11px' }}
            >
              {copiedSessionId ? 'Copied' : 'Copy Session ID'}
            </button>
          </div>
        </div>
        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
          {(!llmConfig || llmConfig.interviewerTokenRequired) && renderInterviewerAccess()}
          {session.llmSelectionPinned ? (
            <span style={{ fontSize: '12px', color: theme.textSecondary }}>
              Model: {activeLLM.provider} / {activeLLM.model}
            </span>
          ) : canConfigureLLM && providers.length > 0 && renderModelPicker(activeLLM, handleSetLLM, llmBusy || Boolean(busyAction) || session.status === 'published')}
          {showReport ? (
            <button
              type="button"
              onClick={() => setShowReport(false)}
              style={buttonStyle('secondary', false)}
            >
              Back to Rounds
            </button>
          ) : (
            <button
              type="button"
              onClick={handleLoadReport}
              disabled={Boolean(busyAction)}
              style={buttonStyle(allFrozen ? 'primary' : 'secondary', Boolean(busyAction))}
            >
              {busyAction === 'report' ? 'Loading Report...' : 'Load Report'}
            </button>
          )}
        </div>
      </div>

      {canManageSessionKey && (
        <div style={{ padding: '12px', marginBottom: '12px', border: `1px solid ${theme.border}`, borderRadius: '6px' }}>
          <p style={{ marginTop: 0, fontSize: '12px', color: theme.textSecondary }}>
            {session.llmCredentialReady === undefined
              ? 'Key status could not be confirmed. Select Check access to retry, or enter a new key.'
              : session.llmCredentialReady
                ? 'A temporary provider key is active.'
                : 'Enter a new temporary key to resume inference.'}
          </p>
          {renderProviderKey(llmBusy || Boolean(busyAction))}
          <div style={{ display: 'flex', gap: '8px', marginTop: '8px' }}>
            <button
              type="button"
              onClick={() => handleSetLLM(activeLLM.provider, activeLLM.model, providerKey.trim())}
              disabled={!providerKey.trim() || llmBusy || Boolean(busyAction)}
              style={buttonStyle('primary', !providerKey.trim() || llmBusy || Boolean(busyAction))}
            >
              Save temporary key
            </button>
            {session.llmCredentialReady && (
              <button
                type="button"
                onClick={handleRevokeKey}
                disabled={llmBusy || Boolean(busyAction)}
                style={buttonStyle('secondary', llmBusy || Boolean(busyAction))}
              >
                Remove temporary key
              </button>
            )}
          </div>
        </div>
      )}

      {/* Inline Error / Status */}
      {errorMessage && (
        <div style={{
          padding: '10px 14px',
          marginBottom: '14px',
          borderRadius: '6px',
          border: `1px solid ${theme.error}`,
          backgroundColor: isDarkMode ? 'rgba(248, 113, 113, 0.12)' : '#FEF2F2',
          color: theme.error,
          fontSize: '13px'
        }}>
          {errorMessage}
        </div>
      )}

      {statusMessage && (
        <div style={{
          padding: '10px 14px',
          marginBottom: '14px',
          borderRadius: '6px',
          border: `1px solid ${theme.success}`,
          backgroundColor: isDarkMode ? 'rgba(52, 211, 153, 0.12)' : '#ECFDF5',
          color: theme.success,
          fontSize: '13px'
        }}>
          {statusMessage}
        </div>
      )}

      {/* Main Content: Report or Two-Column Layout */}
      {showReport ? (
        renderReportView()
      ) : (
        <div style={{
          display: 'grid',
          gridTemplateColumns: '280px 1fr',
          gap: '16px',
          alignItems: 'start'
        }}>
          {/* Left Column: Round List */}
          <RoundNavList
            rounds={rounds}
            selectedRoundId={selectedRound ? selectedRound.id : ''}
            remainingByRound={remainingByRound}
            isDarkMode={isDarkMode}
            onSelectRound={(id) => {
              setPendingFinishRoundId(null)
              setSelectedRoundId(id)
            }}
            badgeStyle={badgeStyle}
            formatSeconds={formatSeconds}
            theme={theme}
          />

          {/* Right Column: Active Round Workspace */}
          <div>
            {renderRoundWorkspace(selectedRound)}
          </div>
        </div>
      )}
    </div>
  )
}
