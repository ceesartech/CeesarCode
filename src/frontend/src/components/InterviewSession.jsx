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
  fetchLLMConfig,
  setSessionLLM,
  getInterviewerToken,
  setInterviewerToken
} from '../interviewApi'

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
  const draft = round && round.draft ? round.draft : {}
  const language = draft.language || (round && round.language) || 'python'
  const files = draft.files && typeof draft.files === 'object' ? draft.files : {}
  const fileNames = Object.keys(files)
  const fileName = fileNames.length > 0 ? fileNames[0] : defaultFileName(language)
  const code = fileNames.length > 0 ? (files[fileName] || '') : ''
  const notes = draft.notes || ''
  const reviewComments = Array.isArray(draft.reviewComments) ? draft.reviewComments : []
  const sections = draft.sections && typeof draft.sections === 'object' ? draft.sections : {}
  return { fileName, code, notes, language, reviewComments, sections }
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
  const rating = round && round.rating ? round.rating : null
  const dims = rating && rating.dimensions ? rating.dimensions : {}
  return {
    outcome: typeof dims.outcome === 'number' ? dims.outcome : 0,
    reasoning: typeof dims.reasoning === 'number' ? dims.reasoning : 0,
    verification: typeof dims.verification === 'number' ? dims.verification : 0,
    notes: rating && rating.notes ? rating.notes : ''
  }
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
    return 'Interviewer token required. Please enter the interviewer token in the session header.'
  }
  return msg || fallback
}

export default function InterviewSession({ isDarkMode }) {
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
  // Provider and model selector, so the per-session override is reachable without curl.
  const [llmConfig, setLlmConfig] = useState(null)
  const [llmSelection, setLlmSelection] = useState({ provider: '', model: '' })
  const [llmBusy, setLlmBusy] = useState(false)

  const [session, setSession] = useState(null)
  const [selectedRoundId, setSelectedRoundId] = useState('')
  const [remainingByRound, setRemainingByRound] = useState({})
  const [interviewerToken, setInterviewerTokenState] = useState(() => getInterviewerToken())
  const expiresAtByRoundRef = useRef({})
  const refetchedZeroRef = useRef(new Set())

  const [draftsByRound, setDraftsByRound] = useState({})
  const [runResultsByRound, setRunResultsByRound] = useState({})
  const [stdinByRound, setStdinByRound] = useState({})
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
    loadPools()
    loadLLMConfig()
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
      try {
        const data = await getInterview(activeSessionId)
        if (cancelled || !mountedRef.current) return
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
        if (cancelled || !mountedRef.current) return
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

  const handleInterviewerTokenChange = (value) => {
    setInterviewerTokenState(value)
    setInterviewerToken(value)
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
        if (r && r.id && !next[r.id]) {
          next[r.id] = buildInitialDraft(r)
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
    try {
      const data = await getInterview(sessionId)
      if (!mountedRef.current) return null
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

  const loadLLMConfig = async () => {
    try {
      const data = await fetchLLMConfig()
      if (!mountedRef.current) return
      setLlmConfig(data)
      const fallback = data && data.default ? data.default : { provider: '', model: '' }
      setLlmSelection((prev) => ({
        provider: prev.provider || fallback.provider,
        model: prev.model || fallback.model
      }))
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to load the model list.'))
    }
  }

  // Applies a provider and model to the active session. Both must be allowlisted server side.
  const handleSetLLM = async (provider, model) => {
    if (!session || llmBusy || busyAction) return
    setLlmSelection({ provider, model })
    setLlmBusy(true)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await setSessionLLM(session.id, provider, model)
      if (!mountedRef.current) return
      const updated = data && data.session ? data.session : null
      setSession((prev) => (prev ? {
        ...prev,
        llmProvider: updated && updated.llmProvider ? updated.llmProvider : provider,
        llmModel: updated && updated.llmModel ? updated.llmModel : model
      } : prev))
      setStatusMessage(`Model set to ${provider} / ${model}.`)
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to set the model.'))
    } finally {
      if (mountedRef.current) {
        setLlmBusy(false)
      }
    }
  }

  const handleStartSession = async () => {
    if (!selectedTrackId || busyAction) return
    setBusyAction('create')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await createInterview(selectedTrackId, candidateLabel, selectedPoolId)
      if (!mountedRef.current) return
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

  const loadPools = async () => {
    try {
      const data = await fetchPools()
      if (!mountedRef.current) return
      setPools(Array.isArray(data && data.pools) ? data.pools : [])
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to load question pools.'))
    }
  }

  const handleCreatePool = async () => {
    if (poolBusy) return
    if (!poolForm.company.trim() || !poolForm.role.trim() || !poolForm.level.trim()) {
      setErrorMessage('Company, role and level are required to generate a pool.')
      return
    }
    setPoolBusy(true)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await createPool({
        company: poolForm.company.trim(),
        role: poolForm.role.trim(),
        level: poolForm.level.trim(),
        count: parseInt(poolForm.count, 10) || 5
      })
      if (!mountedRef.current) return
      const pool = data && data.pool
      await loadPools()
      if (pool && pool.id) {
        setSelectedPoolId(pool.id)
        setStatusMessage(`Generated ${pool.questions ? pool.questions.length : 0} questions for ${pool.label}.`)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to generate a question pool.'))
    } finally {
      if (mountedRef.current) {
        setPoolBusy(false)
      }
    }
  }

  const updateDraftField = (roundId, field, value, fallbackRound) => {
    setDraftsByRound((prev) => {
      const current = prev[roundId] || buildInitialDraft(fallbackRound)
      return {
        ...prev,
        [roundId]: {
          ...current,
          [field]: value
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
      notes: draft.notes,
      language: draft.language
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
      setErrorMessage(err.message || 'Assistant request failed.')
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

  const handleRunRound = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`run-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const payload = { ...buildPayloadForRound(round), stdin: stdinByRound[round.id] || '' }
      const data = await runRound(session.id, round.id, payload)
      if (!mountedRef.current) return
      const result = data && data.result ? data.result : null
      setRunResultsByRound((prev) => ({
        ...prev,
        [round.id]: result
      }))
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(err.message || 'Failed to run code.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleFinishRound = async (round) => {
    if (!session || !round || busyAction) return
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
        return { ...prev, [round.id]: { ...current, notes: prefix + spoken.trim() } }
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
      setErrorMessage(err.message || 'Failed to summarise notes.')
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleSubmitRating = async (round) => {
    if (!session || !round || busyAction) return
    setBusyAction(`rating-${round.id}`)
    setErrorMessage('')
    setStatusMessage('')
    try {
      const form = ratingsByRound[round.id] || buildInitialRating(round)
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
      setErrorMessage(formatApiError(err, 'Failed to generate the LLM review.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handleLoadReport = async () => {
    if (!session || busyAction) return
    setBusyAction('report')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await getReport(session.id)
      if (!mountedRef.current) return
      if (data && data.report) {
        setReport(data.report)
        setShowReport(true)
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to load report.'))
    } finally {
      if (mountedRef.current) {
        setBusyAction('')
      }
    }
  }

  const handlePublishReport = async () => {
    if (!session || busyAction) return
    setBusyAction('publish')
    setErrorMessage('')
    setStatusMessage('')
    try {
      const data = await publishReport(session.id)
      if (!mountedRef.current) return
      if (data && data.report) {
        setReport(data.report)
        setShowReport(true)
        setStatusMessage('Report published.')
      }
    } catch (err) {
      if (!mountedRef.current) return
      setErrorMessage(formatApiError(err, 'Failed to publish report.'))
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

  // View 1: Track Picker (no active session)
  if (!session) {
    const trackList = Array.isArray(tracks) ? tracks : []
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
            Select a track to begin a timed, auditable interview session.
          </p>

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
                onClick={loadTrackList}
                style={buttonStyle('secondary', false)}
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
              <div style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))',
                gap: '12px',
                marginBottom: '18px'
              }}>
                {trackList.map((track) => {
                  const isSelected = track.id === selectedTrackId
                  const roundCount = Array.isArray(track.rounds) ? track.rounds.length : 0
                  return (
                    <div
                      key={track.id}
                      onClick={() => setSelectedTrackId(track.id)}
                      style={{
                        padding: '16px',
                        borderRadius: '8px',
                        border: `2px solid ${isSelected ? theme.primary : theme.border}`,
                        backgroundColor: isSelected ? (isDarkMode ? 'rgba(59, 130, 246, 0.1)' : '#EFF6FF') : theme.surface,
                        cursor: 'pointer'
                      }}
                    >
                      <div style={{ fontWeight: '700', fontSize: '15px', marginBottom: '6px' }}>
                        {track.title}
                      </div>
                      <div style={{ fontSize: '13px', color: theme.textSecondary, marginBottom: '12px', lineHeight: '1.4' }}>
                        {track.description || 'No description provided.'}
                      </div>
                      <div style={{ display: 'flex', gap: '12px', fontSize: '12px', color: theme.textSecondary }}>
                        <span>{track.totalMinutes || 0} min total</span>
                        <span>{roundCount} {roundCount === 1 ? 'round' : 'rounds'}</span>
                      </div>
                    </div>
                  )
                })}
              </div>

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
                  <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '6px', color: theme.textSecondary }}>
                    Candidate Label (optional)
                  </label>
                  <input
                    type="text"
                    value={candidateLabel}
                    onChange={(e) => setCandidateLabel(e.target.value)}
                    placeholder="e.g. Candidate A"
                    style={inputStyle}
                  />
                </div>
                <button
                  type="button"
                  onClick={handleStartSession}
                  disabled={!selectedTrackId || busyAction === 'create'}
                  style={buttonStyle('primary', !selectedTrackId || busyAction === 'create')}
                >
                  {busyAction === 'create' ? 'Starting...' : 'Start Session'}
                </button>
              </div>
            </div>
          )}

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
                  Generate a set of questions, then each session draws a random one for every round
                  that is not judged against test fixtures. Executable rounds keep their fixture-backed
                  question, because a generated question has no test cases.
                </div>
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
                  onClick={handleCreatePool}
                  disabled={poolBusy}
                  style={buttonStyle('primary', poolBusy)}
                >
                  {poolBusy ? 'Generating...' : 'Generate pool'}
                </button>
                <button
                  type="button"
                  onClick={loadPools}
                  disabled={poolBusy}
                  style={buttonStyle('secondary', poolBusy)}
                >
                  Refresh list
                </button>
                {pools.length > 0 && (
                  <select
                    value={selectedPoolId}
                    onChange={(e) => setSelectedPoolId(e.target.value)}
                    style={{ ...inputStyle, maxWidth: '320px' }}
                  >
                    <option value="">No pool (static questions)</option>
                    {pools.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.label} ({p.count})
                      </option>
                    ))}
                  </select>
                )}
              </div>

              {pools.length === 0 && (
                <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                  No pools yet. Generating one needs a configured provider key on the server.
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    )
  }

  // View 2: Active Session
  const rounds = Array.isArray(session.rounds) ? session.rounds : []
  const selectedRound = rounds.find((r) => r && r.id === selectedRoundId) || (rounds.length > 0 ? rounds[0] : null)
  const allFrozen = rounds.length > 0 && rounds.every((r) => r && r.status === 'frozen')

  const renderRoundWorkspace = (round) => {
    if (!round) {
      return (
        <div style={{ padding: '24px', color: theme.textSecondary, fontSize: '14px' }}>
          No rounds found in this session.
        </div>
      )
    }

    const draft = draftsByRound[round.id] || buildInitialDraft(round)
    const runResult = runResultsByRound[round.id] || null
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
                    onClick={() => handleFinishRound(round)}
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
              <div style={{ fontSize: '12px', color: theme.textSecondary }}>
                {round.draft && round.draft.savedAt ? `Last saved: ${round.draft.savedAt}` : 'Not saved yet'}
              </div>
              {isCodeOrModeling && (
                <label style={{ display: 'flex', flexDirection: 'column', gap: '4px', fontSize: '12px', color: theme.textSecondary }}>
                  Program input (stdin) for Run
                  <textarea
                    value={stdinByRound[round.id] || ''}
                    onChange={(e) => {
                      const value = e.target.value
                      setStdinByRound((prev) => ({ ...prev, [round.id]: value }))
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
                  onClick={() => handleFinishRound(round)}
                  disabled={isBusy}
                  style={buttonStyle('danger', isBusy)}
                >
                  {busyAction === `finish-${round.id}` ? 'Finishing...' : 'Finish'}
                </button>
              </div>
            </div>

            {isCodeOrModeling && runResult && (
              <div style={{
                padding: '12px',
                borderRadius: '6px',
                border: `1px solid ${theme.border}`,
                backgroundColor: theme.codeBackground,
                fontFamily: '"SF Mono", Monaco, Consolas, monospace',
                fontSize: '12px'
              }}>
                <div style={{ fontWeight: '700', marginBottom: '8px', color: theme.text }}>
                  Run Verdict: {runResult.verdict || 'unknown'}
                </div>
                <div style={{ marginBottom: '8px' }}>
                  <div style={{ color: theme.textSecondary, marginBottom: '2px' }}>stdout:</div>
                  <pre style={{ margin: 0, whiteSpace: 'pre-wrap', wordBreak: 'break-word', color: theme.text }}>
                    {runResult.stdout || '(empty)'}
                  </pre>
                </div>
                <div>
                  <div style={{ color: theme.textSecondary, marginBottom: '2px' }}>stderr:</div>
                  <pre style={{ margin: 0, whiteSpace: 'pre-wrap', wordBreak: 'break-word', color: theme.error }}>
                    {runResult.stderr || '(empty)'}
                  </pre>
                </div>
              </div>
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
                    placeholder="Ask the assistant..."
                    style={{ ...inputStyle, flex: 1 }}
                  />
                  <button
                    type="button"
                    onClick={() => handleSendAssistant(round)}
                    disabled={isBusy || !assistantInput.trim()}
                    style={buttonStyle('primary', isBusy || !assistantInput.trim())}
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
                    Submitted File ({draft.fileName})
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
                    {draft.code || '(empty)'}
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
                  {draft.notes || '(none)'}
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
                  Grading in progress. The verdict appears here when the judge finishes.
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
                  Grading failed because of an infrastructure error. It is not counted against the candidate; an interviewer can review the frozen artifact.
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
                    Judge Verdict: {round.verdict.verdict} ({round.verdict.passed || 0}/{round.verdict.total || 0} tests passed)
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
                  disabled={isBusy || !draft.notes || !draft.notes.trim()}
                  style={buttonStyle('secondary', isBusy)}
                  title={!draft.notes || !draft.notes.trim() ? 'There are no notes to summarise' : 'Summarise the candidate notes'}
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
                <span style={{ fontSize: '14px', fontWeight: '700' }}>LLM Interviewer Review</span>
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
                <span style={{ fontSize: '14px', fontWeight: '700' }}>Interviewer Rating (0-4)</span>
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

  const renderReportView = () => {
    if (!report) {
      return (
        <div style={{ padding: '24px', color: theme.textSecondary, fontSize: '14px' }}>
          No report loaded yet.
        </div>
      )
    }
    const reportRounds = Array.isArray(report.rounds) ? report.rounds : []
    const pendingList = Array.isArray(report.pending) ? report.pending : []
    const priorities = report.candidateView && Array.isArray(report.candidateView.priorities)
      ? report.candidateView.priorities
      : []
    // Without the interviewer token the server returns only the published candidate view.
    const isCandidateView = !Array.isArray(report.rounds)

    return (
      <div style={{
        padding: '20px',
        borderRadius: '8px',
        border: `1px solid ${theme.border}`,
        backgroundColor: theme.surface,
        display: 'flex',
        flexDirection: 'column',
        gap: '16px'
      }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '12px' }}>
          <div>
            <h3 style={{ margin: '0 0 4px 0', fontSize: '18px', fontWeight: '700' }}>
              Interview Report: {report.trackTitle || report.track}
            </h3>
            <div style={{ fontSize: '13px', color: theme.textSecondary }}>
              {typeof report.total === 'number' && (
                <>
                  Total Score: <strong style={{ color: theme.text }}>{report.total.toFixed(2)}</strong>
                  {' | '}
                </>
              )}
              Status: {report.published ? 'Published' : 'Draft'}
              {' | '}
              {report.complete ? 'Complete' : 'Incomplete'}
            </div>
          </div>
          <div style={{ display: 'flex', gap: '8px' }}>
            <button
              type="button"
              onClick={handleLoadReport}
              disabled={Boolean(busyAction)}
              style={buttonStyle('secondary', Boolean(busyAction))}
            >
              Refresh Report
            </button>
            {!isCandidateView && (
              <button
                type="button"
                onClick={handlePublishReport}
                disabled={Boolean(busyAction) || Boolean(report.published)}
                style={buttonStyle('primary', Boolean(busyAction) || Boolean(report.published))}
              >
                {report.published ? 'Published' : (busyAction === 'publish' ? 'Publishing...' : 'Publish')}
              </button>
            )}
          </div>
        </div>

        {pendingList.length > 0 && (
          <div style={{
            padding: '12px',
            borderRadius: '6px',
            border: `1px solid ${theme.warning}`,
            backgroundColor: isDarkMode ? 'rgba(251, 191, 36, 0.1)' : '#FFFBEB',
            fontSize: '13px'
          }}>
            <div style={{ fontWeight: '600', color: theme.warning, marginBottom: '6px' }}>
              Pending Rounds
            </div>
            <ul style={{ margin: 0, paddingLeft: '18px', color: theme.text }}>
              {pendingList.map((title, idx) => (
                <li key={`pending-${idx}`}>{title}</li>
              ))}
            </ul>
          </div>
        )}

        <div style={{ overflowX: 'auto' }}>
          <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px' }}>
            <thead>
              <tr style={{ borderBottom: `1px solid ${theme.border}`, textAlign: 'left', color: theme.textSecondary }}>
                <th style={{ padding: '8px' }}>Round</th>
                <th style={{ padding: '8px' }}>Weight</th>
                <th style={{ padding: '8px' }}>Outcome</th>
                <th style={{ padding: '8px' }}>Reasoning</th>
                <th style={{ padding: '8px' }}>Verification</th>
                <th style={{ padding: '8px' }}>Round Score</th>
                <th style={{ padding: '8px' }}>Source</th>
                <th style={{ padding: '8px' }}>State</th>
              </tr>
            </thead>
            <tbody>
              {reportRounds.map((r, idx) => (
                <tr key={r.id || `report-round-${idx}`} style={{ borderBottom: `1px solid ${theme.border}` }}>
                  <td style={{ padding: '8px', fontWeight: '600' }}>{r.title}</td>
                  <td style={{ padding: '8px' }}>{r.weight}</td>
                  <td style={{ padding: '8px' }}>{typeof r.outcome === 'number' ? r.outcome.toFixed(2) : '0.00'}</td>
                  <td style={{ padding: '8px' }}>{typeof r.reasoning === 'number' ? r.reasoning.toFixed(2) : '0.00'}</td>
                  <td style={{ padding: '8px' }}>{typeof r.verification === 'number' ? r.verification.toFixed(2) : '0.00'}</td>
                  <td style={{ padding: '8px', fontWeight: '600' }}>{typeof r.roundScore === 'number' ? r.roundScore.toFixed(2) : '0.00'}</td>
                  <td style={{ padding: '8px' }}>{r.source || 'none'}</td>
                  <td style={{ padding: '8px' }}>{r.complete ? 'Complete' : 'Pending'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        {/* Both contributions, side by side. The human rating is what scores the round. */}
        {Array.isArray(report.rounds) && report.rounds.some((r) => r.llmReview) && (
          <div style={{
            padding: '12px',
            borderRadius: '6px',
            border: `1px solid ${theme.border}`,
            backgroundColor: theme.background
          }}>
            <div style={{ fontSize: '13px', fontWeight: '700', marginBottom: '8px' }}>
              LLM Review vs Human Review
            </div>
            {report.rounds.filter((r) => r.llmReview).map((r) => (
              <div key={`aid-${r.id}`} style={{ marginBottom: '10px', fontSize: '12px' }}>
                <div style={{ fontWeight: '600', marginBottom: '2px' }}>
                  {r.title} <span style={{ fontWeight: '400', color: theme.textSecondary }}>(Scored by: {r.source || 'none'})</span>
                </div>
                <div style={{ color: theme.textSecondary }}>
                  LLM: reasoning {r.llmReview.dimensions ? r.llmReview.dimensions.reasoning : '-'},
                  {' '}verification {r.llmReview.dimensions ? r.llmReview.dimensions.verification : '-'},
                  {' '}status {r.llmReview.status}
                </div>
                {r.llmReview.notes && (
                  <div style={{ color: theme.textSecondary, fontStyle: 'italic', marginTop: '2px' }}>
                    {r.llmReview.notes}
                  </div>
                )}
                {r.source === 'human' ? (
                  <div style={{ color: theme.text, marginTop: '2px' }}>
                    Human: reasoning {typeof r.reasoning === 'number' ? r.reasoning.toFixed(2) : '0.00'}, verification {typeof r.verification === 'number' ? r.verification.toFixed(2) : '0.00'}
                    {r.notes ? ` - ${r.notes}` : ''}
                  </div>
                ) : (
                  <div style={{ color: theme.textSecondary, marginTop: '2px' }}>
                    No human review yet.
                  </div>
                )}
              </div>
            ))}
          </div>
        )}

        {priorities.length > 0 && (
          <div style={{
            padding: '12px',
            borderRadius: '6px',
            border: `1px solid ${theme.border}`,
            backgroundColor: theme.background
          }}>
            <div style={{ fontSize: '13px', fontWeight: '700', marginBottom: '6px' }}>
              Candidate Priorities
            </div>
            <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '13px', color: theme.textSecondary }}>
              {priorities.map((p, idx) => (
                <li key={`priority-${idx}`}>{p}</li>
              ))}
            </ul>
          </div>
        )}
      </div>
    )
  }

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
          <div style={{ fontSize: '12px', color: theme.textSecondary }}>
            Session ID: {session.id} | Status: {session.status}
          </div>
        </div>
        <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
          <div style={{ display: 'flex', gap: '6px', alignItems: 'center' }}>
            <label
              htmlFor="cq-interviewer-token"
              style={{ fontSize: '11px', color: theme.textSecondary, whiteSpace: 'nowrap' }}
            >
              Interviewer token
            </label>
            <input
              id="cq-interviewer-token"
              type="password"
              value={interviewerToken}
              onChange={(e) => handleInterviewerTokenChange(e.target.value)}
              placeholder="Token"
              style={{ ...inputStyle, padding: '6px 8px', fontSize: '12px', width: '130px' }}
            />
          </div>
          {llmConfig && Array.isArray(llmConfig.providers) && (
            <div style={{ display: 'flex', gap: '6px', alignItems: 'center' }}>
              <span style={{ fontSize: '11px', color: theme.textSecondary }}>Model</span>
              <select
                value={llmSelection.provider}
                onChange={(e) => {
                  const provider = llmConfig.providers.find((p) => p.id === e.target.value)
                  const model = provider && provider.models.length > 0 ? provider.models[0].id : ''
                  handleSetLLM(e.target.value, model)
                }}
                disabled={llmBusy || Boolean(busyAction)}
                style={{ ...inputStyle, padding: '6px 8px', fontSize: '12px', maxWidth: '190px' }}
              >
                {llmConfig.providers.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}{p.configured ? '' : ' (no key)'}
                  </option>
                ))}
              </select>
              <select
                value={llmSelection.model}
                onChange={(e) => handleSetLLM(llmSelection.provider, e.target.value)}
                disabled={llmBusy || Boolean(busyAction)}
                style={{ ...inputStyle, padding: '6px 8px', fontSize: '12px', maxWidth: '210px' }}
              >
                {((llmConfig.providers.find((p) => p.id === llmSelection.provider) || {}).models || []).map((m) => (
                  <option key={m.id} value={m.id}>{m.label}</option>
                ))}
              </select>
              {llmBusy && <span style={{ fontSize: '11px', color: theme.textSecondary }}>saving...</span>}
            </div>
          )}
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
          <div style={{
            display: 'flex',
            flexDirection: 'column',
            gap: '8px'
          }}>
            {rounds.map((r) => {
              const isSelected = selectedRound && r.id === selectedRound.id
              const rem = typeof remainingByRound[r.id] === 'number'
                ? remainingByRound[r.id]
                : Math.max(0, Math.floor(r.remainingSeconds || 0))
              const timeUp = r.status === 'active' && rem === 0
              return (
                <div
                  key={r.id}
                  onClick={() => setSelectedRoundId(r.id)}
                  style={{
                    padding: '12px',
                    borderRadius: '8px',
                    border: `2px solid ${isSelected ? theme.primary : theme.border}`,
                    backgroundColor: isSelected ? (isDarkMode ? 'rgba(59, 130, 246, 0.1)' : '#EFF6FF') : theme.surface,
                    cursor: 'pointer'
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '8px', marginBottom: '6px' }}>
                    <span style={{ fontWeight: '600', fontSize: '14px' }}>{r.title}</span>
                    <span style={badgeStyle(r.status)}>{r.status}</span>
                  </div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: '12px', color: theme.textSecondary }}>
                    <span>Weight: {r.weight || 0}</span>
                    {r.status === 'active' && (
                      <span style={{
                        fontFamily: 'monospace',
                        fontWeight: '700',
                        color: timeUp ? theme.error : theme.primary
                      }}>
                        {timeUp ? 'Time is up' : formatSeconds(rem)}
                      </span>
                    )}
                  </div>
                </div>
              )
            })}
          </div>

          {/* Right Column: Active Round Workspace */}
          <div>
            {renderRoundWorkspace(selectedRound)}
          </div>
        </div>
      )}
    </div>
  )
}
