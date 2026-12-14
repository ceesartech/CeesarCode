export const FLOAT_MEAN_PUBLIC_SAMPLE = Object.freeze({
  id: 'float-mean-part-1',
  label: 'Sample 1',
  stdin: '3\n1.5 2.5 3.5\n',
  expectedStdout: '2.5'
})

const KNOWN_JUDGE_VERDICTS = new Set([
  'Accepted',
  'Rejected',
  'Wrong Answer',
  'Time Limit Exceeded',
  'Memory Limit Exceeded',
  'Runtime Error',
  'Compilation Error'
])

// Allow the default executor budgets, plus queue and cleanup time (see callExecutor).
export const PRACTICE_RUN_TIMEOUT_MS = 90000
export const PRACTICE_SUBMIT_TIMEOUT_MS = 370000

export function getPracticePublicSample(problemId, partNumber = 0) {
  const normalizedPart = Number.isInteger(partNumber) ? partNumber : 0
  if (problemId === 'float-mean' && normalizedPart === 0) {
    return FLOAT_MEAN_PUBLIC_SAMPLE
  }
  return null
}

export function getPracticeContextKey(problemId, partNumber = 0) {
  const safeId = typeof problemId === 'string' ? problemId : ''
  const safePart = Number.isInteger(partNumber) && partNumber >= 0 ? partNumber : 0
  return `${safeId}::${safePart}`
}

export function createPracticeInputState(problemId, partNumber = 0) {
  const sample = getPracticePublicSample(problemId, partNumber)
  return {
    mode: sample ? 'sample' : 'custom',
    customInput: ''
  }
}

export function switchPracticeInputMode(inputState, nextMode, problemId, partNumber = 0) {
  const current = inputState && typeof inputState === 'object'
    ? inputState
    : createPracticeInputState(problemId, partNumber)
  const sample = getPracticePublicSample(problemId, partNumber)
  if (nextMode === 'sample' && sample) {
    return {
      ...current,
      mode: 'sample'
    }
  }
  return {
    ...current,
    mode: 'custom'
  }
}

export function updatePracticeCustomInput(inputState, value) {
  const current = inputState && typeof inputState === 'object'
    ? inputState
    : { mode: 'custom', customInput: '' }
  return {
    ...current,
    customInput: typeof value === 'string' ? value : ''
  }
}

export function resolveEffectiveProgramInput(inputState, problemId, partNumber = 0) {
  const sample = getPracticePublicSample(problemId, partNumber)
  if (inputState?.mode === 'sample' && sample) {
    return sample.stdin
  }
  return typeof inputState?.customInput === 'string' ? inputState.customInput : ''
}

const sourceNames = Object.freeze({
  python: 'Main.py', cpp: 'Main.cpp', c: 'Main.c', java: 'Main.java',
  kotlin: 'Main.kt', scala: 'Main.scala', go: 'main.go', rust: 'main.rs',
  swift: 'main.swift', ruby: 'main.rb', javascript: 'main.js', typescript: 'main.ts',
  bash: 'script.sh', sh: 'script.sh', sql: 'Main.sql'
})

export function practiceFilesForCode(language, code) {
  const fileName = Object.hasOwn(sourceNames, language) ? sourceNames[language] : 'code.txt'
  return { [fileName]: code }
}

export function carryPracticeCodeForward(drafts, acceptedPart, code) {
  const nextPart = acceptedPart + 1
  return {
    ...drafts,
    [acceptedPart]: code,
    [nextPart]: Object.hasOwn(drafts, nextPart) ? drafts[nextPart] : code
  }
}

export function buildPracticeRunPayload({ language, files, input = '' }) {
  if (typeof language !== 'string' || !language.trim()) {
    throw new Error('Language is required for Run.')
  }
  if (!files || typeof files !== 'object' || Array.isArray(files) || Object.keys(files).length === 0) {
    throw new Error('Source files are required for Run.')
  }
  return {
    language,
    files,
    input: typeof input === 'string' ? input : ''
  }
}

export function buildPracticeSubmitPayload({ problemId, language, files, partNumber = 0 }) {
  if (typeof problemId !== 'string' || !problemId.trim()) {
    throw new Error('ProblemID is required for Submit.')
  }
  if (typeof language !== 'string' || !language.trim()) {
    throw new Error('Language is required for Submit.')
  }
  if (!files || typeof files !== 'object' || Array.isArray(files) || Object.keys(files).length === 0) {
    throw new Error('Source files are required for Submit.')
  }
  const safePart = Number.isInteger(partNumber) && partNumber >= 0 ? partNumber : 0
  return {
    ProblemID: problemId,
    Language: language,
    Files: files,
    PartNumber: safePart
  }
}

function extractErrorMessage(rawText, status) {
  if (typeof rawText === 'string' && rawText.trim()) {
    try {
      const parsed = JSON.parse(rawText)
      if (parsed && typeof parsed === 'object') {
        if (typeof parsed.error === 'string' && parsed.error.trim()) return parsed.error
        if (typeof parsed.message === 'string' && parsed.message.trim()) return parsed.message
      }
    } catch {
      return rawText.trim()
    }
    return rawText.trim()
  }
  return `HTTP ${status || 'error'}`
}

export function parseRunResponse(status, ok, rawText) {
  if (!ok) {
    return {
      ok: false,
      stdout: '',
      stderr: '',
      error: extractErrorMessage(rawText, status)
    }
  }
  let data = null
  try {
    data = JSON.parse(rawText)
  } catch {
    return {
      ok: false,
      stdout: '',
      stderr: '',
      error: 'Invalid response from server'
    }
  }
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    return {
      ok: false,
      stdout: '',
      stderr: '',
      error: 'Invalid response from server'
    }
  }
  if (typeof data.result !== 'string' || typeof data.error !== 'string') {
    return {
      ok: false,
      stdout: '',
      stderr: '',
      error: 'Malformed run output from server'
    }
  }
  return {
    ok: true,
    stdout: data.result,
    stderr: data.error,
    error: ''
  }
}

export function parseSubmitResponse(status, ok, rawText) {
  if (!ok) {
    return {
      ok: false,
      verdict: '',
      isAccepted: false,
      shouldMarkSubmitted: false,
      shouldAdvance: false,
      details: null,
      error: extractErrorMessage(rawText, status)
    }
  }
  let data = null
  try {
    data = JSON.parse(rawText)
  } catch {
    return {
      ok: false,
      verdict: '',
      isAccepted: false,
      shouldMarkSubmitted: false,
      shouldAdvance: false,
      details: null,
      error: 'Malformed submission response from server.'
    }
  }
  if (!data || typeof data !== 'object' || Array.isArray(data) || typeof data.verdict !== 'string' || !data.verdict.trim()) {
    return {
      ok: false,
      verdict: '',
      isAccepted: false,
      shouldMarkSubmitted: false,
      shouldAdvance: false,
      details: null,
      error: 'Malformed submission response from server.'
    }
  }
  if (data.verdict === 'Error' || (Array.isArray(data.tests) && data.tests.some((test) => test?.status === 'IE'))) {
    const errMsg = (typeof data.error === 'string' && data.error.trim())
      ? data.error
      : ((typeof data.message === 'string' && data.message.trim()) ? data.message : 'Execution infrastructure error.')
    return {
      ok: false,
      verdict: 'Error',
      isAccepted: false,
      shouldMarkSubmitted: false,
      shouldAdvance: false,
      details: data,
      error: errMsg
    }
  }
  if (!KNOWN_JUDGE_VERDICTS.has(data.verdict)) {
    return {
      ok: false,
      verdict: data.verdict,
      isAccepted: false,
      shouldMarkSubmitted: false,
      shouldAdvance: false,
      details: data,
      error: `Unknown judge verdict: ${data.verdict}`
    }
  }
  const isAccepted = data.verdict === 'Accepted'
  if (isAccepted && (!Array.isArray(data.tests) || !data.tests.length || data.tests.some((test) => test?.status !== 'AC'))) {
    return {
      ok: false,
      verdict: '',
      isAccepted: false,
      shouldMarkSubmitted: false,
      shouldAdvance: false,
      details: null,
      error: 'The judge did not report a passing test suite.'
    }
  }
  return {
    ok: true,
    verdict: data.verdict,
    isAccepted,
    shouldMarkSubmitted: isAccepted,
    shouldAdvance: isAccepted,
    details: data,
    error: ''
  }
}

export function createIdleRunState() {
  return {
    status: 'idle',
    stdout: '',
    stderr: '',
    error: '',
    stale: false,
    contextKey: '',
    snapshot: null
  }
}

export function createIdleSubmitState() {
  return {
    status: 'idle',
    verdict: '',
    message: '',
    details: null,
    error: '',
    stale: false,
    contextKey: '',
    snapshot: null
  }
}

export function markRunStateStale(runState, { code, language, input }) {
  if (!runState || runState.status === 'idle' || !runState.snapshot) {
    return runState
  }
  const changed =
    runState.snapshot.code !== code ||
    runState.snapshot.language !== language ||
    runState.snapshot.input !== input
  if (runState.stale === changed) {
    return runState
  }
  return {
    ...runState,
    stale: changed
  }
}

export function markSubmitStateStale(submitState, { code, language }) {
  if (!submitState || submitState.status === 'idle' || !submitState.snapshot) {
    return submitState
  }
  const changed =
    submitState.snapshot.code !== code ||
    submitState.snapshot.language !== language
  if (submitState.stale === changed) {
    return submitState
  }
  return {
    ...submitState,
    stale: changed
  }
}

// A ref or lazily created state can hold this slot across renders. Identity keeps
// an older request's callbacks from clearing or advancing a newer action.
export function createPracticeActionSlot() {
  let active = null
  return {
    start(contextKey) {
      if (active) return null
      active = { contextKey, controller: new AbortController() }
      return active
    },
    isCurrent(action, contextKey) {
      return Boolean(action && active === action && action.contextKey === contextKey)
    },
    release(action) {
      if (!action || active !== action) return false
      active = null
      return true
    },
    cancel() {
      const cancelled = active
      active = null
      cancelled?.controller.abort()
    }
  }
}

export async function executePracticeRequest({
  url,
  payload,
  timeoutMs = PRACTICE_RUN_TIMEOUT_MS,
  fetchImpl = fetch,
  signal
}) {
  const controller = new AbortController()
  let timedOut = false
  let abortedByContext = false

  const onExternalAbort = () => {
    abortedByContext = true
    controller.abort()
  }

  if (signal) {
    if (signal.aborted) {
      return {
        ok: false,
        status: 0,
        rawText: '',
        timedOut: false,
        abortedByContext: true,
        error: 'Request cancelled.'
      }
    }
    signal.addEventListener('abort', onExternalAbort, { once: true })
  }

  const timerId = setTimeout(() => {
    timedOut = true
    controller.abort()
  }, timeoutMs)

  try {
    const response = await fetchImpl(url, {
      method: 'POST',
      mode: 'same-origin',
      redirect: 'error',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      signal: controller.signal
    })
    const rawText = await response.text()
    return {
      ok: response.ok,
      status: response.status,
      rawText,
      timedOut: false,
      abortedByContext: false,
      error: ''
    }
  } catch (err) {
    if (abortedByContext) {
      return {
        ok: false,
        status: 0,
        rawText: '',
        timedOut: false,
        abortedByContext: true,
        error: 'Request cancelled.'
      }
    }
    if (timedOut || err?.name === 'AbortError') {
      return {
        ok: false,
        status: 0,
        rawText: '',
        timedOut: true,
        abortedByContext: false,
        error: 'Stopped waiting for the server. The submission or run may still be in progress.'
      }
    }
    return {
      ok: false,
      status: 0,
      rawText: '',
      timedOut: false,
      abortedByContext: false,
      error: err?.message ? `Network error: ${err.message}` : 'Network error. Please try again.'
    }
  } finally {
    clearTimeout(timerId)
    if (signal) {
      signal.removeEventListener('abort', onExternalAbort)
    }
  }
}
