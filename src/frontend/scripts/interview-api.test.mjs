import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'
import {
  captureInterviewerAccess, createInterview, createPool, createResearchDraft, createVerifiedCodingPilot,
  generateLLMReview, pairInterviewer, revokeSessionLLMKey, setInterviewerToken, setSessionLLM, signOutInterviewer
} from '../src/interviewApi.js'

const realFetch = globalThis.fetch
afterEach(() => { globalThis.fetch = realFetch })

function captureRequest() {
  const calls = []
  globalThis.fetch = async (path, options) => {
    calls.push({ path, options })
    return { ok: true, json: async () => ({}) }
  }
  return calls
}

const llm = { provider: 'openai', model: 'fake-model', apiKey: 'test-only-credential' }

test('pool and session creation carry the same LLM selection in a nonredirecting request body', async () => {
  const calls = captureRequest()
  await createPool({ company: 'Example', role: 'ML Engineer', level: 'Senior', llm })
  await createInterview('mle', '', 'pool-id', llm)
  assert.deepEqual(calls.map(({ path }) => path), ['/api/v1/interviews/pools', '/api/v1/interviews'])
  for (const { options } of calls) {
    assert.equal(options.mode, 'same-origin')
    assert.equal(options.redirect, 'error')
    assert.deepEqual(JSON.parse(options.body).llm, llm)
  }
  assert.equal(JSON.parse(calls[1].options.body).poolId, 'pool-id')
})

test('verified coding pilot requests one SWE question with the selected provider and no search', async () => {
  const calls = captureRequest()
  await createVerifiedCodingPilot({ company: ' Example ', role: ' Developer ', level: ' Mid ', count: 20, llm })
  assert.equal(calls.length, 1)
  const [{ path, options }] = calls
  assert.equal(path, '/api/v1/interviews/pools')
  assert.equal(options.mode, 'same-origin')
  assert.equal(options.redirect, 'error')
  assert.deepEqual(JSON.parse(options.body), {
    company: 'Example', role: 'Developer', level: 'Mid',
    questionType: 'verified-coding-pilot', interviewType: 'swe', count: 1, llm
  })
})

for (const [interviewType, role] of [['swe', 'Developer'], ['mle', 'ML Engineer'], ['quant-research', 'Quant Researcher']]) {
  test(`verified coding pilot sends the explicit ${interviewType} track`, async () => {
    const calls = captureRequest()
    await createVerifiedCodingPilot({ company: ' Example ', role: ` ${role} `, level: ' Senior ', interviewType, llm })
    assert.equal(calls.length, 1)
    assert.deepEqual(JSON.parse(calls[0].options.body), {
      company: 'Example', role, level: 'Senior',
      questionType: 'verified-coding-pilot', interviewType, count: 1, llm
    })
  })
}

test('restoring an edited interviewer token does not revive an in-flight pool result', async (t) => {
  const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage')
  const entries = new Map()
  Object.defineProperty(globalThis, 'sessionStorage', {
    configurable: true,
    value: {
      getItem: (key) => entries.get(key) ?? null,
      setItem: (key, value) => entries.set(key, value),
      removeItem: (key) => entries.delete(key)
    }
  })
  t.after(() => {
    if (originalStorage) Object.defineProperty(globalThis, 'sessionStorage', originalStorage)
    else delete globalThis.sessionStorage
  })

  let releaseResponse
  globalThis.fetch = () => new Promise((resolve) => { releaseResponse = resolve })
  setInterviewerToken('test-interviewer-a')
  const isCurrent = captureInterviewerAccess()
  const pending = createPool({ llm })
  assert.equal(isCurrent(), true)

  setInterviewerToken('test-interviewer-b')
  assert.equal(isCurrent(), false)
  setInterviewerToken('test-interviewer-a')
  const isFresh = captureInterviewerAccess()
  releaseResponse({ ok: true, json: async () => ({ pool: { id: 'test-pool' } }) })
  assert.equal((await pending).pool.id, 'test-pool')
  assert.equal(isCurrent(), false, 'The late pool response must not be used after any token edit')
  assert.equal(isFresh(), true, 'A new request can use the restored token')
})

test('plain practice creation has no LLM fields; re-entry and revocation target only the session', async () => {
  const calls = captureRequest()
  await createInterview('quant-research', '', '')
  await setSessionLLM('session-id', llm.provider, llm.model, llm.apiKey)
  await revokeSessionLLMKey('session-id')
  assert.deepEqual(JSON.parse(calls[0].options.body), { track: 'quant-research' })
  assert.equal(calls[1].path, '/api/v1/interviews/session-id/llm')
  assert.equal(calls[1].options.redirect, 'error')
  assert.deepEqual(JSON.parse(calls[1].options.body), llm)
  assert.equal(calls[2].path, calls[1].path)
  assert.equal(calls[2].options.method, 'DELETE')
  assert.equal(calls[2].options.body, undefined)
})

test('an unavailable credential is distinguishable from other inference errors', async () => {
  globalThis.fetch = async () => ({
    ok: false,
    status: 409,
    json: async () => ({ error: 'The temporary credential is unavailable.', code: 'llm_credential_unavailable' })
  })
  await assert.rejects(generateLLMReview('session-id', 'round-id'), { code: 'llm_credential_unavailable' })
})

test('research draft preview posts to /api/v1/interviews/research-draft with same-origin and no redirects', async () => {
  const calls = captureRequest()
  const pilotLLM = { provider: 'openai', model: 'gpt-6.2-astra', apiKey: 'test-only-credential' }
  const requestId = '11111111-1111-4111-8111-111111111111'
  await createResearchDraft({ requestId, track: 'swe', level: 'mid', llm: pilotLLM })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].path, '/api/v1/interviews/research-draft')
  assert.equal(calls[0].options.method, 'POST')
  assert.equal(calls[0].options.mode, 'same-origin')
  assert.equal(calls[0].options.redirect, 'error')
  assert.deepEqual(JSON.parse(calls[0].options.body), {
    requestId,
    track: 'swe',
    level: 'mid',
    llm: pilotLLM
  })
})

test('pairInterviewer and signOutInterviewer use same-origin without redirects or browser storage writes', async () => {
  const calls = captureRequest()
  const before = captureInterviewerAccess()
  await pairInterviewer('setup-code-123')
  assert.equal(before(), false, 'pairing must invalidate prior access snapshot')
  const afterPair = captureInterviewerAccess()
  await signOutInterviewer()
  assert.equal(afterPair(), false, 'sign-out must invalidate prior access snapshot')

  assert.equal(calls.length, 2)
  assert.equal(calls[0].path, '/api/v1/interviewer/pair')
  assert.equal(calls[0].options.method, 'POST')
  assert.equal(calls[0].options.mode, 'same-origin')
  assert.equal(calls[0].options.credentials, 'same-origin')
  assert.equal(calls[0].options.redirect, 'error')
  assert.deepEqual(JSON.parse(calls[0].options.body), { code: 'setup-code-123' })

  assert.equal(calls[1].path, '/api/v1/interviewer/sign-out')
  assert.equal(calls[1].options.method, 'POST')
  assert.equal(calls[1].options.mode, 'same-origin')
  assert.equal(calls[1].options.credentials, 'same-origin')
  assert.equal(calls[1].options.redirect, 'error')
  assert.deepEqual(JSON.parse(calls[1].options.body), {})
})
