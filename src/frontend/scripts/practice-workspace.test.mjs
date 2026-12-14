import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { transformWithEsbuild } from 'vite'

async function loadModule(relativePath, mocks = {}) {
  const sourcePath = fileURLToPath(new URL(relativePath, import.meta.url))
  const { code } = await transformWithEsbuild(readFileSync(sourcePath, 'utf8'), sourcePath, {
    loader: 'jsx',
    jsx: 'transform',
    format: 'cjs'
  })
  const mod = { exports: {} }
  const baseRequire = createRequire(sourcePath)
  const customRequire = (specifier) => {
    if (specifier.endsWith('.css')) return {}
    if (mocks[specifier]) return mocks[specifier]
    return baseRequire(specifier)
  }
  new Function('require', 'exports', 'module', code)(customRequire, mod.exports, mod)
  return mod.exports
}

const practiceExecution = await loadModule('../src/practiceExecution.js')
const {
  getPracticePublicSample,
  createPracticeInputState,
  switchPracticeInputMode,
  updatePracticeCustomInput,
  resolveEffectiveProgramInput,
  getPracticeContextKey,
  practiceFilesForCode,
  carryPracticeCodeForward,
  buildPracticeRunPayload,
  buildPracticeSubmitPayload,
  createPracticeActionSlot,
  parseRunResponse,
  parseSubmitResponse,
  createIdleRunState,
  createIdleSubmitState,
  markRunStateStale,
  markSubmitStateStale,
  executePracticeRequest
} = practiceExecution

const {
  default: PracticeCodingWorkspace
} = await loadModule('../src/components/PracticeCodingWorkspace.jsx', {
  '../practiceExecution': practiceExecution
})

const theme = {
  background: '#FFFFFF',
  surface: '#F3F4F6',
  text: '#111827',
  textSecondary: '#4B5563',
  border: '#E5E7EB',
  primary: '#2563EB',
  secondary: '#6B7280',
  success: '#16A34A',
  warning: '#F59E0B',
  error: '#DC2626',
  codeBackground: '#F8FAFC'
}

function renderWorkspace(overrides = {}) {
  const props = {
    problemId: 'float-mean',
    partNumber: 0,
    isMultiPart: false,
    partsCount: 0,
    submittedParts: {},
    canRunOrSubmit: true,
    selectedLanguage: 'python',
    onLanguageChange: () => {},
    code: 'print(2.5)',
    onCodeChange: () => {},
    onClearCode: () => {},
    inputState: createPracticeInputState('float-mean', 0),
    onInputModeChange: () => {},
    onCustomInputChange: () => {},
    runState: createIdleRunState(),
    submitState: createIdleSubmitState(),
    isRunning: false,
    isSubmitting: false,
    onRun: () => {},
    onSubmit: () => {},
    onClearRun: () => {},
    onClearSubmit: () => {},
    theme,
    isDarkMode: false,
    renderEditor: ({ value }) => React.createElement('textarea', { 'data-mock-editor': 'true', value, readOnly: true }),
    ...overrides
  }
  return renderToStaticMarkup(React.createElement(PracticeCodingWorkspace, props))
}

test('public sample is scoped strictly to float-mean part 1', () => {
  const sample = getPracticePublicSample('float-mean', 0)
  assert.ok(sample)
  assert.equal(sample.stdin, '3\n1.5 2.5 3.5\n')
  assert.equal(sample.expectedStdout, '2.5')

  assert.equal(getPracticePublicSample('float-mean', 1), null)
  assert.equal(getPracticePublicSample('two-sum', 0), null)
  assert.equal(getPracticePublicSample('', 0), null)
})

test('custom input preserves exact whitespace and survives Sample/Custom flips', () => {
  let state = createPracticeInputState('float-mean', 0)
  assert.equal(state.mode, 'sample')
  assert.equal(resolveEffectiveProgramInput(state, 'float-mean', 0), '3\n1.5 2.5 3.5\n')

  state = switchPracticeInputMode(state, 'custom', 'float-mean', 0)
  assert.equal(state.mode, 'custom')
  assert.equal(resolveEffectiveProgramInput(state, 'float-mean', 0), '')

  state = updatePracticeCustomInput(state, '  2\n 4.0   6.0 \n')
  assert.equal(resolveEffectiveProgramInput(state, 'float-mean', 0), '  2\n 4.0   6.0 \n')

  state = switchPracticeInputMode(state, 'sample', 'float-mean', 0)
  assert.equal(state.mode, 'sample')
  assert.equal(resolveEffectiveProgramInput(state, 'float-mean', 0), '3\n1.5 2.5 3.5\n')

  state = switchPracticeInputMode(state, 'custom', 'float-mean', 0)
  assert.equal(state.mode, 'custom')
  assert.equal(resolveEffectiveProgramInput(state, 'float-mean', 0), '  2\n 4.0   6.0 \n')

  const otherProblemState = createPracticeInputState('two-sum', 0)
  assert.equal(otherProblemState.mode, 'custom')
  assert.equal(otherProblemState.customInput, '')
  assert.notEqual(getPracticeContextKey('float-mean', 0), getPracticeContextKey('float-mean', 1))
  assert.notEqual(getPracticeContextKey('float-mean', 0), getPracticeContextKey('two-sum', 0))
})

test('payload builders enforce Run and Submit contract shapes', () => {
  const runPayload = buildPracticeRunPayload({
    language: 'python',
    files: { 'solution.py': 'print(input())' },
    input: '  hello \n'
  })
  assert.deepEqual(runPayload, {
    language: 'python',
    files: { 'solution.py': 'print(input())' },
    input: '  hello \n'
  })

  const emptyInputRun = buildPracticeRunPayload({
    language: 'python',
    files: { 'solution.py': 'print(1)' },
    input: ''
  })
  assert.equal(emptyInputRun.input, '')

  const submitPayload = buildPracticeSubmitPayload({
    problemId: 'float-mean',
    language: 'python',
    files: { 'solution.py': 'print(2.5)' },
    partNumber: 0
  })
  assert.deepEqual(submitPayload, {
    ProblemID: 'float-mean',
    Language: 'python',
    Files: { 'solution.py': 'print(2.5)' },
    PartNumber: 0
  })
  assert.equal('input' in submitPayload, false)
})

test('practice payloads use the names required by the C and SQL executors', () => {
  for (const [language, fileName, code] of [
    ['c', 'Main.c', 'int main(void) { return 0; }'],
    ['sql', 'Main.sql', 'SELECT 1;']
  ]) {
    const files = practiceFilesForCode(language, code)
    assert.deepEqual(buildPracticeRunPayload({ language, files }).files, { [fileName]: code })
    assert.deepEqual(buildPracticeSubmitPayload({ problemId: 'practice', language, files }).Files, { [fileName]: code })
  }
})

test('accepted multipart code seeds only a part with no draft yet', () => {
  assert.deepEqual(carryPracticeCodeForward({}, 0, 'accepted code'), { 0: 'accepted code', 1: 'accepted code' })
  for (const draft of ['different code', '']) {
    const saved = { 0: 'older code', 1: draft }
    assert.deepEqual(carryPracticeCodeForward(saved, 0, 'accepted code'), { 0: 'accepted code', 1: draft })
    assert.deepEqual(saved, { 0: 'older code', 1: draft })
  }
})

test('parseRunResponse separates stdout and stderr and handles errors', () => {
  const okBoth = parseRunResponse(200, true, JSON.stringify({ result: '2.5\n', error: 'warning: precision\n' }))
  assert.deepEqual(okBoth, {
    ok: true,
    stdout: '2.5\n',
    stderr: 'warning: precision\n',
    error: ''
  })

  const okEmpty = parseRunResponse(200, true, JSON.stringify({ result: '', error: '' }))
  assert.deepEqual(okEmpty, {
    ok: true,
    stdout: '',
    stderr: '',
    error: ''
  })

  const httpErr = parseRunResponse(400, false, JSON.stringify({ error: 'No files provided' }))
  assert.equal(httpErr.ok, false)
  assert.match(httpErr.error, /No files provided/)

  const malformed = parseRunResponse(200, true, 'not-json')
  assert.equal(malformed.ok, false)
  assert.match(malformed.error, /Invalid response/)
  assert.equal(parseRunResponse(200, true, '{}').ok, false)
})

test('parseSubmitResponse only marks submitted/advance on valid Accepted verdict', () => {
  const accepted = parseSubmitResponse(200, true, JSON.stringify({ verdict: 'Accepted', tests: [{ name: '01.in', status: 'AC', time_ms: 12, message: '' }] }))
  assert.equal(accepted.ok, true)
  assert.equal(accepted.verdict, 'Accepted')
  assert.equal(accepted.shouldMarkSubmitted, true)
  assert.equal(accepted.shouldAdvance, true)

  const wrong = parseSubmitResponse(200, true, JSON.stringify({ verdict: 'Wrong Answer' }))
  assert.equal(wrong.ok, true)
  assert.equal(wrong.verdict, 'Wrong Answer')
  assert.equal(wrong.shouldMarkSubmitted, false)
  assert.equal(wrong.shouldAdvance, false)

  const rejected = parseSubmitResponse(200, true, JSON.stringify({
    verdict: 'Rejected', tests: [{ name: '01.in', status: 'WA', time_ms: 12, message: '' }]
  }))
  assert.equal(rejected.ok, true)
  assert.equal(rejected.verdict, 'Rejected')
  assert.equal(rejected.shouldAdvance, false)

  for (const tests of [undefined, [], [{ status: 'WA' }], [{ status: 'IE' }]]) {
    const incomplete = parseSubmitResponse(200, true, JSON.stringify({ verdict: 'Accepted', tests }))
    assert.equal(incomplete.ok, false)
    assert.equal(incomplete.shouldMarkSubmitted, false)
    assert.equal(incomplete.shouldAdvance, false)
  }

  const infraErr = parseSubmitResponse(200, true, JSON.stringify({ verdict: 'Error', error: 'sandbox failed' }))
  assert.equal(infraErr.ok, false)
  assert.equal(infraErr.verdict, 'Error')
  assert.equal(infraErr.shouldMarkSubmitted, false)
  assert.equal(infraErr.shouldAdvance, false)

  const unknownVerdict = parseSubmitResponse(200, true, JSON.stringify({ verdict: 'MysteryVerdict' }))
  assert.equal(unknownVerdict.ok, false)
  assert.equal(unknownVerdict.shouldMarkSubmitted, false)
  assert.equal(unknownVerdict.shouldAdvance, false)

  const malformed = parseSubmitResponse(200, true, '{broken')
  assert.equal(malformed.ok, false)
  assert.equal(malformed.shouldMarkSubmitted, false)
  assert.equal(malformed.shouldAdvance, false)

  const http500 = parseSubmitResponse(500, false, 'Execution failed')
  assert.equal(http500.ok, false)
  assert.equal(http500.shouldMarkSubmitted, false)
  assert.equal(http500.shouldAdvance, false)
})

test('stale tracking distinguishes Run edits from Submit edits', () => {
  const runDone = {
    status: 'done',
    stdout: '2.5',
    stderr: '',
    error: '',
    stale: false,
    contextKey: 'float-mean::0',
    snapshot: { code: 'print(2.5)', language: 'python', input: '3\n1.5 2.5 3.5\n' }
  }
  assert.equal(markRunStateStale(runDone, { code: 'print(2.5)', language: 'python', input: '3\n1.5 2.5 3.5\n' }).stale, false)
  assert.equal(markRunStateStale(runDone, { code: 'print(2.5)', language: 'python', input: 'custom' }).stale, true)
  assert.equal(markRunStateStale(runDone, { code: 'print(3.0)', language: 'python', input: '3\n1.5 2.5 3.5\n' }).stale, true)

  const submitDone = {
    status: 'done',
    verdict: 'Accepted',
    message: '',
    details: null,
    error: '',
    stale: false,
    contextKey: 'float-mean::0',
    snapshot: { code: 'print(2.5)', language: 'python' }
  }
  assert.equal(markSubmitStateStale(submitDone, { code: 'print(2.5)', language: 'python' }).stale, false)
  assert.equal(markSubmitStateStale(submitDone, { code: 'print(2.5)', language: 'cpp' }).stale, true)
  assert.equal(markSubmitStateStale(submitDone, { code: 'print(3.0)', language: 'python' }).stale, true)
})

test('executePracticeRequest aborts on timeout and context abort', async () => {
  const slowFetch = (_url, { signal }) => new Promise((_resolve, reject) => {
    signal.addEventListener('abort', () => {
      const err = new Error('Aborted')
      err.name = 'AbortError'
      reject(err)
    })
  })

  const timedOut = await executePracticeRequest({
    url: '/api/run',
    payload: { language: 'python', files: { 'main.py': 'print(1)' }, input: '' },
    timeoutMs: 15,
    fetchImpl: slowFetch
  })
  assert.equal(timedOut.ok, false)
  assert.equal(timedOut.timedOut, true)
  assert.equal(timedOut.abortedByContext, false)

  const externalController = new AbortController()
  const promise = executePracticeRequest({
    url: '/api/run',
    payload: { language: 'python', files: { 'main.py': 'print(1)' }, input: '' },
    timeoutMs: 5000,
    signal: externalController.signal,
    fetchImpl: slowFetch
  })
  externalController.abort()
  const aborted = await promise
  assert.equal(aborted.ok, false)
  assert.equal(aborted.abortedByContext, true)
})

test('PracticeCodingWorkspace renders Program input, Sample/Custom scoping, separate streams, and distinct Run/Submit', () => {
  const htmlFloatMean = renderWorkspace({
    problemId: 'float-mean',
    partNumber: 0,
    runState: {
      status: 'done',
      stdout: '2.5\n',
      stderr: 'warn line',
      error: '',
      stale: true,
      contextKey: 'float-mean::0',
      snapshot: { code: 'old', language: 'python', input: '3\n1.5 2.5 3.5\n' }
    },
    submitState: {
      status: 'done',
      verdict: 'Accepted',
      message: '',
      details: { verdict: 'Accepted', tests: [{ status: 'AC' }] },
      error: '',
      stale: false,
      contextKey: 'float-mean::0',
      snapshot: { code: 'print(2.5)', language: 'python' }
    }
  })

  assert.match(htmlFloatMean, /Program input \(stdin\)/)
  assert.match(htmlFloatMean, />Sample</)
  assert.match(htmlFloatMean, />Custom</)
  assert.match(htmlFloatMean, /Expected output/)
  assert.match(htmlFloatMean, /2\.5/)
  assert.match(htmlFloatMean, /Run output \(not graded\)/)
  assert.match(htmlFloatMean, /Standard output \(stdout\)/)
  assert.match(htmlFloatMean, /Standard error \(stderr\)/)
  assert.match(htmlFloatMean, /warn line/)
  assert.match(htmlFloatMean, /Submission result/)
  assert.match(htmlFloatMean, /Accepted/)
  assert.match(htmlFloatMean, /Passed 1 of 1 test cases/)
  assert.match(htmlFloatMean, /Submit grades against tests independent of Program input/)
  assert.match(htmlFloatMean, /Stale/)

  const htmlOtherProblem = renderWorkspace({
    problemId: 'two-sum',
    partNumber: 0,
    inputState: createPracticeInputState('two-sum', 0),
    runState: {
      status: 'done',
      stdout: '',
      stderr: '',
      error: '',
      stale: false,
      contextKey: 'two-sum::0',
      snapshot: { code: 'print(1)', language: 'python', input: '' }
    }
  })
  assert.doesNotMatch(htmlOtherProblem, />Sample</)
  assert.match(htmlOtherProblem, /\(No output\)/)
})

test('an in-flight action blocks another click and cannot clear work started after navigation', () => {
  const slot = createPracticeActionSlot()
  const first = slot.start('float-mean::0')
  assert.ok(first)
  assert.equal(slot.start('float-mean::0'), null)
  assert.equal(slot.isCurrent(first, 'float-mean::0'), true)
  assert.equal(slot.isCurrent(first, 'float-mean::1'), false)
  slot.cancel()
  assert.equal(first.controller.signal.aborted, true)

  const second = slot.start('float-mean::1')
  assert.ok(second)
  assert.equal(slot.release(first), false)
  assert.equal(slot.isCurrent(second, 'float-mean::1'), true)
  assert.equal(slot.release(second), true)
  assert.equal(slot.isCurrent(second, 'float-mean::1'), false)
})

test('execution shortcuts are not global practice shortcuts', () => {
  const appSource = readFileSync(fileURLToPath(new URL('../src/App.jsx', import.meta.url)), 'utf8')
  const globalKeyIdx = appSource.indexOf('const handleGlobalKeyDown')
  assert.ok(globalKeyIdx !== -1)
  const end = appSource.indexOf("window.addEventListener('keydown', handleGlobalKeyDown)", globalKeyIdx)
  assert.ok(end > globalKeyIdx)
  assert.doesNotMatch(appSource.slice(globalKeyIdx, end), /e\.key === 'F5'|\b(?:runCode|submitCode)\(/)
})
