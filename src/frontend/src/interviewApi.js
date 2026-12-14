const BASE_URL = '/api/v1/interviews'
const INTERVIEWER_TOKEN_KEY = 'cq_interviewer_token'
let interviewerAccessRevision = 0

export function getInterviewerToken() {
  try {
    if (typeof sessionStorage === 'undefined') {
      return ''
    }
    return sessionStorage.getItem(INTERVIEWER_TOKEN_KEY) || ''
  } catch (err) {
    return ''
  }
}

export function setInterviewerToken(token) {
  // Restoring a previous token must not revive work started before the edit.
  interviewerAccessRevision += 1
  try {
    if (typeof sessionStorage === 'undefined') {
      return
    }
    if (token) {
      sessionStorage.setItem(INTERVIEWER_TOKEN_KEY, token)
    } else {
      sessionStorage.removeItem(INTERVIEWER_TOKEN_KEY)
    }
  } catch (err) {
    // Ignore storage errors in restricted environments.
  }
}

export function captureInterviewerAccess() {
  const revision = interviewerAccessRevision
  const token = getInterviewerToken()
  return () => revision === interviewerAccessRevision && token === getInterviewerToken()
}

async function request(url, options) {
  const token = getInterviewerToken()
  const headers = { ...(options && options.headers ? options.headers : {}) }
  if (token) {
    headers['X-Interviewer-Token'] = token
  }
  const response = await fetch(url, {
    ...(options || {}),
    headers,
    mode: 'same-origin',
    credentials: 'same-origin',
    redirect: 'error',
    signal: AbortSignal.timeout(300_000)
  })
  let data = null
  try {
    data = await response.json()
  } catch (err) {
    data = null
  }
  if (!response.ok) {
    const message = data && data.error
      ? data.error
      : `Request failed with status ${response.status}`
    const error = new Error(message)
    if (typeof data?.code === 'string') error.code = data.code
    throw error
  }
  return data
}

export { request as requestAsInterviewer }

function postJson(url, body) {
  return request(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {})
  })
}

export function fetchTracks() {
  return request(`${BASE_URL}/tracks`, { method: 'GET' })
}

export function createInterview(track, candidateLabel, poolId, llm) {
  const payload = { track }
  if (candidateLabel && candidateLabel.trim()) {
    payload.candidateLabel = candidateLabel.trim()
  }
  if (poolId) {
    payload.poolId = poolId
  }
  if (llm) {
    payload.llm = llm
  }
  return postJson(BASE_URL, payload)
}

export function getInterview(id) {
  return request(`${BASE_URL}/${encodeURIComponent(id)}`, { method: 'GET' })
}

export function startRound(id, rid) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/start`,
    {}
  )
}

export function saveDraft(id, rid, payload) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/draft`,
    payload
  )
}

export function runRound(id, rid, payload) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/run`,
    payload
  )
}

export function finishRound(id, rid, payload) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/finish`,
    payload
  )
}

export function submitRating(id, payload) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/ratings`,
    payload
  )
}

export function sendAssistantMessage(id, rid, payload) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/assistant/messages`,
    payload
  )
}

export function recordAssistantDecision(id, rid, payload) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/assistant/decisions`,
    payload
  )
}

export function generateLLMReview(id, rid) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/llm-review`,
    {}
  )
}

export function summarizeNotes(id, rid) {
  return postJson(
    `${BASE_URL}/${encodeURIComponent(id)}/rounds/${encodeURIComponent(rid)}/notes-summary`,
    {}
  )
}

export function fetchPools() {
  return request(`${BASE_URL}/pools`, { method: 'GET' })
}

export function createPool(payload) {
  return postJson(`${BASE_URL}/pools`, payload)
}

export function createVerifiedCodingPilot({ company, role, level, interviewType, track, llm }) {
  return createPool({
    company: company.trim(),
    role: role.trim(),
    level: level.trim(),
    questionType: 'verified-coding-pilot',
    interviewType: interviewType || track || 'swe',
    count: 1,
    llm
  })
}

export function createResearchDraft({ requestId, track, level, llm }) {
  const id = requestId || (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : '')
  return postJson(`${BASE_URL}/research-draft`, {
    requestId: id,
    track,
    level,
    ...(llm ? { llm } : {})
  })
}

export function pairInterviewer(code) {
  interviewerAccessRevision += 1
  return postJson('/api/v1/interviewer/pair', { code })
}

export function signOutInterviewer() {
  interviewerAccessRevision += 1
  return postJson('/api/v1/interviewer/sign-out', {})
}

export function fetchLLMConfig() {
  return request('/api/v1/llm/config', { method: 'GET' })
}

export function setSessionLLM(id, provider, model, apiKey) {
  return postJson(`${BASE_URL}/${encodeURIComponent(id)}/llm`, { provider, model, ...(apiKey ? { apiKey } : {}) })
}

export function revokeSessionLLMKey(id) {
  return request(`${BASE_URL}/${encodeURIComponent(id)}/llm`, { method: 'DELETE' })
}

export function getReport(id) {
  return request(`${BASE_URL}/${encodeURIComponent(id)}/report`, { method: 'GET' })
}

export function publishReport(id) {
  return postJson(`${BASE_URL}/${encodeURIComponent(id)}/publish`, {})
}
