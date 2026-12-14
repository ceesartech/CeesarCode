import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { transformWithEsbuild } from 'vite'

const pilotSourcePath = fileURLToPath(new URL('../src/components/VerifiedCodingPilot.jsx', import.meta.url))
const { code: pilotCode } = await transformWithEsbuild(readFileSync(pilotSourcePath, 'utf8'), pilotSourcePath, {
  loader: 'jsx',
  jsx: 'transform',
  format: 'cjs'
})
const pilotMod = { exports: {} }
new Function('require', 'exports', 'module', pilotCode)(createRequire(import.meta.url), pilotMod.exports, pilotMod)
const {
  default: VerifiedCodingPilot,
  codingPilotAvailability,
  isPoolUsableForTrack,
  filterUsablePools,
  resolvePoolSelection
} = pilotMod.exports

const examplesSourcePath = fileURLToPath(new URL('../src/components/VerifiedCodingExamples.jsx', import.meta.url))
const { code: examplesCode } = await transformWithEsbuild(readFileSync(examplesSourcePath, 'utf8'), examplesSourcePath, {
  loader: 'jsx',
  jsx: 'transform',
  format: 'cjs'
})
const examplesMod = { exports: {} }
new Function('require', 'exports', 'module', examplesCode)(createRequire(import.meta.url), examplesMod.exports, examplesMod)
const {
  default: VerifiedCodingExamples,
  getRoundPublicExamples,
  resolveSampleLoad
} = examplesMod.exports

const enabled = { verifiedCodingPilotEnabled: true, interviewerAuthorized: true }

function render({ track = 'swe', config = enabled, modelReady = true, busy = false } = {}) {
  return renderToStaticMarkup(React.createElement(VerifiedCodingPilot, {
    track,
    availability: codingPilotAvailability(track, config),
    modelReady,
    busy,
    theme: { textSecondary: '#334155', border: '#cbd5e1' },
    buttonStyle: () => ({})
  }))
}

const disabledAction = /<button[^>]*\bdisabled=""[^>]*>Generate verified coding pilot<\/button>/

for (const [name, props, reason] of [
  ['other track', { track: 'quant-dev' }, /Select Software Engineering, ML Engineering, or Quant Research/],
  ['flag off', { config: { ...enabled, verifiedCodingPilotEnabled: false } }, /CQ_VERIFIED_CODING_PILOT=1 make start/],
  ['older server', { config: { interviewerAuthorized: true } }, /does not report pilot availability/],
  ['config missing', { config: null }, /Could not confirm pilot availability/],
  ['browser unpaired', { config: { ...enabled, interviewerAuthorized: false } }, /make setup-code.*Pair browser/],
  ['model not ready', { modelReady: false }, /Choose a provider and model/],
  ['request in progress', { busy: true }, /Wait for the current action/]
]) {
  test(`verified coding pilot is visible but cannot generate: ${name}`, () => {
    const html = render(props)
    assert.match(html, /<h3[^>]*>Verified coding pilot<\/h3>/)
    assert.match(html, disabledAction)
    assert.match(html, reason)
  })
}

test('verified coding pilot can generate when the browser and selected model are ready', () => {
  const html = render()
  assert.match(html, /<button[^>]*>Generate verified coding pilot<\/button>/)
  assert.doesNotMatch(html, disabledAction)
  assert.match(html, /No web search/)
})

test('verifiedCodingPilotTracks overrides legacy flag and tracks have independent readiness', () => {
  const sweOffMleOn = {
    verifiedCodingPilotEnabled: true,
    verifiedCodingPilotTracks: { swe: false, mle: true },
    interviewerAuthorized: true
  }
  assert.equal(codingPilotAvailability('swe', sweOffMleOn), 'off')
  assert.equal(codingPilotAvailability('mle', sweOffMleOn), 'ready')

  const sweOffHtml = render({ track: 'swe', config: sweOffMleOn })
  assert.match(sweOffHtml, disabledAction)
  assert.match(sweOffHtml, /CQ_VERIFIED_CODING_PILOT=1 make start/)

  const mleReadyHtml = render({ track: 'mle', config: sweOffMleOn })
  assert.doesNotMatch(mleReadyHtml, disabledAction)
  assert.match(mleReadyHtml, /Unaided ML Coding/)

  const sweOnMleOff = {
    verifiedCodingPilotEnabled: false,
    verifiedCodingPilotTracks: { swe: true, mle: false },
    interviewerAuthorized: true
  }
  assert.equal(codingPilotAvailability('swe', sweOnMleOff), 'ready')
  assert.equal(codingPilotAvailability('mle', sweOnMleOff), 'off')

  const mleOffHtml = render({ track: 'mle', config: sweOnMleOff })
  assert.match(mleOffHtml, disabledAction)
  assert.match(mleOffHtml, /CQ_VERIFIED_CODING_PILOT_MLE=1 make start/)
})

test('older server without verifiedCodingPilotTracks only falls back for SWE', () => {
  const legacyEnabled = { verifiedCodingPilotEnabled: true, interviewerAuthorized: true }
  assert.equal(codingPilotAvailability('swe', legacyEnabled), 'ready')
  assert.equal(codingPilotAvailability('mle', legacyEnabled), 'unknown')

  const mleUnknownHtml = render({ track: 'mle', config: legacyEnabled })
  assert.match(mleUnknownHtml, disabledAction)
  assert.match(mleUnknownHtml, /does not report pilot availability/)
  assert.match(mleUnknownHtml, /CQ_VERIFIED_CODING_PILOT_MLE=1 make start/)
})

test('MLE pilot requires pairing and unsupported tracks remain unavailable', () => {
  const unpaired = {
    verifiedCodingPilotTracks: { swe: true, mle: true },
    interviewerAuthorized: false
  }
  assert.equal(codingPilotAvailability('mle', unpaired), 'unpaired')
  const unpairedHtml = render({ track: 'mle', config: unpaired })
  assert.match(unpairedHtml, disabledAction)
  assert.match(unpairedHtml, /make setup-code.*Pair browser/)

  const allReady = {
    verifiedCodingPilotTracks: { swe: true, mle: true },
    interviewerAuthorized: true
  }
  assert.equal(codingPilotAvailability('quant-dev', allReady), 'other-track')
  const quantDevHtml = render({ track: 'quant-dev', config: allReady })
  assert.match(quantDevHtml, disabledAction)
})

test('Quant Research readiness is independent and names its numerical coding round', () => {
  const config = { verifiedCodingPilotTracks: { swe: true, mle: true, 'quant-research': false }, interviewerAuthorized: true }
  assert.equal(codingPilotAvailability('quant-research', enabled), 'unknown')
  const offHtml = render({ track: 'quant-research', config })
  assert.match(offHtml, disabledAction)
  assert.match(offHtml, /CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH=1 make start/)
  const quantOnly = { ...config, verifiedCodingPilotTracks: { swe: false, mle: false, 'quant-research': true } }
  assert.equal(codingPilotAvailability('mle', quantOnly), 'off')
  assert.equal(codingPilotAvailability('swe', quantOnly), 'off')
  const readyHtml = render({ track: 'quant-research', config: quantOnly })
  assert.doesNotMatch(readyHtml, disabledAction)
  assert.match(readyHtml, /Unaided Numerical Coding/)
})

test('pool filtering and stale selection keep pilot pools tied to matching track and availability', () => {
  const ordinaryPool = { id: 'std-1', label: 'Standard Pool', count: 5 }
  const swePilot = { id: 'pilot-swe', label: 'SWE Pilot', kind: 'verified-coding-pilot', track: 'swe', count: 1 }
  const mlePilot = { id: 'pilot-mle', label: 'MLE Pilot', kind: 'verified-coding-pilot', track: 'mle', count: 1 }
  const legacySwePilot = { id: 'pilot-legacy', label: 'Legacy Pilot', kind: 'verified-coding-pilot', count: 1 }
  const quantPilot = { id: 'pilot-quant', label: 'Quant Research Pilot', kind: 'verified-coding-pilot', track: 'quant-research', count: 1 }
  const pools = [ordinaryPool, swePilot, mlePilot, legacySwePilot, quantPilot]

  assert.deepEqual(filterUsablePools(pools, 'quant-research', 'ready').map((pool) => pool.id), ['std-1', 'pilot-quant'])
  assert.equal(isPoolUsableForTrack(ordinaryPool, 'quant-research', 'off'), true)
  assert.equal(isPoolUsableForTrack(swePilot, 'swe', 'ready'), true)
  assert.equal(isPoolUsableForTrack(swePilot, 'mle', 'ready'), false)
  assert.equal(isPoolUsableForTrack(mlePilot, 'mle', 'ready'), true)
  assert.equal(isPoolUsableForTrack(mlePilot, 'swe', 'ready'), false)
  assert.equal(isPoolUsableForTrack(legacySwePilot, 'swe', 'ready'), true)
  assert.equal(isPoolUsableForTrack(mlePilot, 'mle', 'off'), false)

  assert.deepEqual(
    filterUsablePools(pools, 'mle', 'ready').map((p) => p.id),
    ['std-1', 'pilot-mle']
  )
  assert.deepEqual(
    filterUsablePools(pools, 'swe', 'ready').map((p) => p.id),
    ['std-1', 'pilot-swe', 'pilot-legacy']
  )
  assert.deepEqual(
    filterUsablePools(pools, 'mle', 'unpaired').map((p) => p.id),
    ['std-1']
  )

  assert.deepEqual(resolvePoolSelection('', pools, 'mle', 'ready'), {
    valid: true, selectedPoolId: '', stale: false, pool: null
  })
  assert.equal(resolvePoolSelection('std-1', pools, 'quant-research', 'other-track').valid, true)
  assert.equal(resolvePoolSelection('pilot-mle', pools, 'mle', 'ready').valid, true)

  const wrongTrack = resolvePoolSelection('pilot-mle', pools, 'swe', 'ready')
  assert.equal(wrongTrack.valid, false)
  assert.equal(wrongTrack.stale, true)
  assert.equal(wrongTrack.selectedPoolId, '')
  assert.match(wrongTrack.reason, /no longer available/)

  const lostAvailability = resolvePoolSelection('pilot-mle', pools, 'mle', 'off')
  assert.equal(lostAvailability.valid, false)
  assert.equal(lostAvailability.stale, true)
  assert.equal(lostAvailability.selectedPoolId, '')

  const missingPool = resolvePoolSelection('deleted-pool', pools, 'mle', 'ready')
  assert.equal(missingPool.valid, false)
  assert.equal(missingPool.stale, true)
  assert.equal(missingPool.selectedPoolId, '')
})

const sampleTheme = {
  text: '#0f172a',
  textSecondary: '#334155',
  border: '#cbd5e1',
  background: '#ffffff',
  codeBackground: '#f8fafc',
  warning: '#b45309'
}

const sampleExamples = [
  { stdin: '3\n1 2 3\n', expectedStdout: '6\n' },
  { stdin: '2\n10 20\n', expectedStdout: '30\n' }
]

test('public examples are hidden for non-pilot, inactive, or missing-samples rounds', () => {
  assert.deepEqual(getRoundPublicExamples(null), [])
  assert.deepEqual(getRoundPublicExamples({ status: 'active', verifiedCodingPilot: false, publicExamples: sampleExamples }), [])
  assert.deepEqual(getRoundPublicExamples({ status: 'finished', verifiedCodingPilot: true, publicExamples: sampleExamples }), [])
  assert.deepEqual(getRoundPublicExamples({ status: 'active', verifiedCodingPilot: true }), [])
  assert.deepEqual(getRoundPublicExamples({ status: 'active', verifiedCodingPilot: true, publicExamples: [] }), [])

  const html = renderToStaticMarkup(React.createElement(VerifiedCodingExamples, {
    round: { id: 'r1', status: 'active', verifiedCodingPilot: true },
    currentStdin: '',
    theme: sampleTheme,
    buttonStyle: () => ({})
  }))
  assert.equal(html, '')
})

test('loading a sample copies exact stdin with line breaks', () => {
  const loaded = resolveSampleLoad({
    currentStdin: '',
    sample: sampleExamples[0],
    sampleIndex: 0
  })
  assert.equal(loaded.needsConfirmation, false)
  assert.equal(loaded.nextStdin, '3\n1 2 3\n')

  // A different sample must not replace nonempty input that happens to match a sample.
  const switched = resolveSampleLoad({
    currentStdin: loaded.nextStdin,
    sample: sampleExamples[1],
    sampleIndex: 1
  })
  assert.equal(switched.needsConfirmation, true)
  assert.equal(switched.nextStdin, '3\n1 2 3\n')
})

test('nonempty custom input is preserved against silent overwrite', () => {
  const custom = '99\n1 2\n'
  const blocked = resolveSampleLoad({
    currentStdin: custom,
    sample: sampleExamples[0],
    sampleIndex: 0
  })
  assert.equal(blocked.needsConfirmation, true)
  assert.equal(blocked.nextStdin, custom)
  assert.equal(blocked.pendingIndex, 0)

  // Editing a previously loaded sample also protects the edited input.
  const edited = resolveSampleLoad({
    currentStdin: '3\n1 2 3\n4\n',
    sample: sampleExamples[1],
    sampleIndex: 1
  })
  assert.equal(edited.needsConfirmation, true)
  assert.equal(edited.nextStdin, '3\n1 2 3\n4\n')

  // Explicit confirmation replaces stdin with the selected sample verbatim.
  const confirmed = resolveSampleLoad({
    currentStdin: custom,
    sample: sampleExamples[0],
    sampleIndex: 0,
    confirmOverwrite: true
  })
  assert.equal(confirmed.needsConfirmation, false)
  assert.equal(confirmed.nextStdin, '3\n1 2 3\n')
})

test('active pilot round renders Load sample input, expected stdout, and Run vs Finish note', () => {
  const html = renderToStaticMarkup(React.createElement(VerifiedCodingExamples, {
    round: {
      id: 'r1',
      status: 'active',
      verifiedCodingPilot: true,
      publicExamples: sampleExamples
    },
    selectedIndex: 0,
    currentStdin: '',
    theme: sampleTheme,
    buttonStyle: () => ({})
  }))
  assert.match(html, /Load sample input/)
  assert.match(html, /Selected sample expected output \(stdout\)/)
  assert.match(html, /6\n/)
  assert.match(html, /Run executes only the input shown/)
  assert.match(html, /Finish grades.*private/i)
})

test('confirmation prompt renders when nonempty custom input would be overwritten', () => {
  const html = renderToStaticMarkup(React.createElement(VerifiedCodingExamples, {
    round: {
      id: 'r1',
      status: 'active',
      verifiedCodingPilot: true,
      publicExamples: sampleExamples
    },
    selectedIndex: 1,
    pendingOverwriteIndex: 1,
    currentStdin: 'custom input',
    theme: sampleTheme,
    buttonStyle: () => ({})
  }))
  assert.match(html, /Replace your current input/)
  assert.match(html, /Replace input/)
  assert.match(html, /Keep current input/)
})

const uiSourcePath = fileURLToPath(new URL('../src/components/InterviewUI.jsx', import.meta.url))
const { code: uiCode } = await transformWithEsbuild(readFileSync(uiSourcePath, 'utf8'), uiSourcePath, {
  loader: 'jsx',
  jsx: 'transform',
  format: 'cjs'
})
const uiMod = { exports: {} }
new Function('require', 'exports', 'module', uiCode)(createRequire(import.meta.url), uiMod.exports, uiMod)
const {
  createRunState,
  beginRun,
  markRunEdit,
  completeRun,
  extractRoundSnapshot,
  formatDraftStatus,
  syncDraftNotes,
  draftNotesPayload,
  copyInterviewId,
  buildInitialRatingValues,
  validateRatingForm,
  formatScoreSourceLabel,
  getCandidateReportScores,
  hasActiveInterviewRound,
  confirmExitInterview,
  RunOutputCard,
  FinishConfirmationBar,
  InterviewReportView,
  TrackCardList,
  RoundNavList
} = uiMod.exports

test('run state marks completed and in-flight results stale on code, stdin, or language edits', () => {
  let state = createRunState()
  state = beginRun(state)
  state = completeRun(state, { verdict: 'ok', stdout: '42\n', stderr: '' })
  assert.equal(state.stale, false)

  state = markRunEdit(state)
  assert.equal(state.stale, true)

  // In-flight edit also marks the resolved result stale.
  state = beginRun(state)
  assert.equal(state.result.stdout, '42\n', 'the previous output remains visible during a new run')
  state = markRunEdit(state)
  state = completeRun(state, { verdict: 'Accepted', stdout: '99\n', stderr: '' })
  assert.equal(state.stale, true)
  assert.equal(state.result.stdout, '99\n')

  const html = renderToStaticMarkup(React.createElement(RunOutputCard, {
    runResult: state.result,
    stale: state.stale,
    theme: { ...sampleTheme, error: '#dc2626' }
  }))
  assert.match(html, /Run completed.*not graded/i)
  assert.doesNotMatch(html, /Accepted/i)
  assert.match(html, /Stale output/i)
})

test('draft status distinguishes saved vs unsaved and frozen snapshot reads server round.draft', () => {
  const round = {
    id: 'r1',
    primitive: 'code',
    language: 'python',
    draft: {
      language: 'python',
      files: { 'Main.py': 'print("server")' },
      notes: 'server notes',
      savedAt: '2026-12-14T10:00:00Z'
    }
  }
  const matchingLocal = extractRoundSnapshot(round)
  assert.equal(matchingLocal.code, 'print("server")')
  assert.equal(matchingLocal.notes, 'server notes')
  assert.deepEqual(formatDraftStatus(matchingLocal, round), {
    dirty: false,
    label: 'Saved at 2026-12-14T10:00:00Z'
  })

  const editedLocal = { ...matchingLocal, code: 'print("unsaved")' }
  const dirtyStatus = formatDraftStatus(editedLocal, round)
  assert.equal(dirtyStatus.dirty, true)
  assert.match(dirtyStatus.label, /Unsaved changes/)
  assert.match(dirtyStatus.label, /2026-12-14T10:00:00Z/)

  // Frozen snapshot ignores unsaved local edits and reads round.draft.
  assert.equal(extractRoundSnapshot(round).code, 'print("server")')
})

test('only deliberately edited notes are submitted and other tabs can refresh untouched notes', () => {
  const firstTab = { notes: '', code: 'print(1)' }
  const secondTab = { ...firstTab, notes: 'Saved reasoning', notesEdited: true }
  assert.deepEqual(draftNotesPayload(firstTab), {})
  assert.deepEqual(draftNotesPayload(secondTab), { notes: 'Saved reasoning' })
  const synced = syncDraftNotes(firstTab, secondTab.notes)
  assert.equal(synced.notes, secondTab.notes)
  assert.deepEqual(draftNotesPayload(synced), {})

  const cleared = { ...synced, notes: '', notesEdited: true }
  assert.deepEqual(draftNotesPayload(syncDraftNotes(cleared, secondTab.notes)), { notes: '' })
  assert.deepEqual(draftNotesPayload(syncDraftNotes(cleared)), {})
})

test('copy Session ID reports success only after a clipboard write', async () => {
  assert.equal(await copyInterviewId(undefined, 'interview-test'), false)
  await assert.rejects(copyInterviewId({ writeText: async () => { throw new Error('denied') } }, 'interview-test'), /denied/)
  const clipboard = { async writeText(value) { this.text = value } }
  assert.equal(await copyInterviewId(clipboard, 'interview-test'), true)
  assert.equal(clipboard.text, 'interview-test')
})

test('finish confirmation bar renders confirm and cancel actions', () => {
  const html = renderToStaticMarkup(React.createElement(FinishConfirmationBar, {
    roundTitle: 'Unaided Coding',
    busy: false,
    theme: { ...sampleTheme, surface: '#ffffff', error: '#dc2626' },
    buttonStyle: () => ({})
  }))
  assert.match(html, /Confirm Finish/)
  assert.match(html, /Cancel/)
  assert.match(html, /submits your current edits/)
  assert.match(html, /freezes your last saved draft/)
})

test('interviewer rating starts empty and rejects silent default zero scores', () => {
  const empty = buildInitialRatingValues(null)
  assert.equal(empty.outcome, '')
  assert.equal(empty.reasoning, '')
  assert.equal(empty.verification, '')
  assert.equal(validateRatingForm(empty).valid, false)
  assert.equal(validateRatingForm({ outcome: 0, reasoning: 0, verification: 0 }).valid, true)
})

test('candidate report renders candidateView.scores safely without reviewer-only fields', () => {
  const candidateReport = {
    sessionId: 's1',
    track: 'swe',
    trackTitle: 'Software Engineering',
    published: true,
    complete: true,
    candidateView: {
      scores: [
        { round: 'Unaided Coding', roundScore: 3.4, complete: true },
        { round: 'System Design', roundScore: 2.8, complete: false }
      ],
      priorities: ['Practice system design and aim to raise it above 2.80.'],
      complete: false
    }
  }
  assert.equal(getCandidateReportScores(candidateReport).length, 2)
  const html = renderToStaticMarkup(React.createElement(InterviewReportView, {
    report: candidateReport,
    isDarkMode: false,
    busyAction: '',
    onLoadReport: () => {},
    onPublishReport: () => {},
    theme: { ...sampleTheme, surface: '#ffffff' },
    buttonStyle: () => ({})
  }))
  assert.match(html, /Unaided Coding/)
  assert.match(html, /3\.40/)
  assert.match(html, /System Design/)
  assert.doesNotMatch(html, /Outcome|Reasoning|Verification|Weight|LLM Review vs Human Review/)
})

test('reviewer report uses clear AI, human, and automated labels without silent default 0.00', () => {
  assert.equal(formatScoreSourceLabel('human'), 'Human rating')
  assert.equal(formatScoreSourceLabel('llm'), 'AI review')
  assert.equal(formatScoreSourceLabel('auto'), 'Automated grading')
  assert.equal(formatScoreSourceLabel('none'), 'Not scored')

  const reviewerReport = {
    track: 'swe',
    trackTitle: 'Software Engineering',
    published: false,
    complete: false,
    total: 3.1,
    rounds: [
      {
        id: 'r1',
        title: 'Unaided Coding',
        weight: 2,
        outcome: 0,
        reasoning: 0,
        verification: 0,
        roundScore: 0,
        source: 'none',
        complete: false,
        llmReview: { status: 'ok', dimensions: { reasoning: 3, verification: 2 }, notes: 'AI note' }
      }
    ]
  }
  const html = renderToStaticMarkup(React.createElement(InterviewReportView, {
    report: reviewerReport,
    isDarkMode: false,
    busyAction: '',
    onLoadReport: () => {},
    onPublishReport: () => {},
    theme: { ...sampleTheme, surface: '#ffffff' },
    buttonStyle: () => ({})
  }))
  assert.match(html, /Not scored/)
  assert.match(html, /No human rating yet/)
  assert.match(html, /AI \(LLM\) Review/)
})

test('track cards and round nav render native keyboard-accessible buttons', () => {
  const trackHtml = renderToStaticMarkup(React.createElement(TrackCardList, {
    tracks: [{ id: 'swe', title: 'Software Engineering', description: 'SWE', totalMinutes: 90, rounds: [{ id: 'r1' }] }],
    selectedTrackId: 'swe',
    isDarkMode: false,
    disabled: false,
    onSelectTrack: () => {},
    theme: { ...sampleTheme, primary: '#2563eb', surface: '#ffffff' }
  }))
  assert.match(trackHtml, /<button[^>]*type="button"[^>]*aria-pressed="true"/)
  assert.match(trackHtml, /Software Engineering/)

  const navHtml = renderToStaticMarkup(React.createElement(RoundNavList, {
    rounds: [{ id: 'r1', title: 'Unaided Coding', status: 'active', weight: 2, remainingSeconds: 600 }],
    selectedRoundId: 'r1',
    remainingByRound: { r1: 600 },
    isDarkMode: false,
    onSelectRound: () => {},
    badgeStyle: () => ({}),
    formatSeconds: (s) => `${s}s`,
    theme: { ...sampleTheme, primary: '#2563eb', surface: '#ffffff', error: '#dc2626' }
  }))
  assert.match(navHtml, /<button[^>]*type="button"[^>]*aria-current="step"/)
  assert.match(navHtml, /Unaided Coding/)
})

test('active interview exit confirmation only prompts when a round is active', () => {
  assert.equal(hasActiveInterviewRound({ rounds: [{ status: 'pending' }, { status: 'frozen' }] }), false)
  assert.equal(hasActiveInterviewRound({ rounds: [{ status: 'active' }] }), true)

  let prompted = 0
  assert.equal(confirmExitInterview(false, () => { prompted += 1; return false }), true)
  assert.equal(prompted, 0)

  assert.equal(confirmExitInterview(true, () => { prompted += 1; return false }), false)
  assert.equal(prompted, 1)
})
