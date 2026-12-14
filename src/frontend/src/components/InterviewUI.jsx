import React from 'react'

function defaultFileName(language) {
  if (language === 'cpp') {
    return 'Main.cpp'
  }
  return 'Main.py'
}

export function createRunState() {
  return { result: null, stale: false, editSeq: 0, inFlightSeq: null }
}

export function markRunEdit(state) {
  const prev = state || createRunState()
  return {
    ...prev,
    editSeq: prev.editSeq + 1,
    stale: Boolean(prev.result)
  }
}

export function beginRun(state) {
  const prev = state || createRunState()
  return {
    ...prev,
    inFlightSeq: prev.editSeq
  }
}

export function completeRun(state, result) {
  const prev = state || createRunState()
  const changedWhileInFlight = prev.inFlightSeq !== null && prev.editSeq !== prev.inFlightSeq
  return {
    ...prev,
    result: result || null,
    stale: changedWhileInFlight,
    inFlightSeq: null
  }
}

export function failRun(state) {
  const prev = state || createRunState()
  return {
    ...prev,
    inFlightSeq: null
  }
}

export function extractRoundSnapshot(round) {
  const draft = round && round.draft ? round.draft : {}
  const language = draft.language || (round && round.language) || 'python'
  const files = draft.files && typeof draft.files === 'object' ? draft.files : {}
  const fileNames = Object.keys(files)
  const fileName = fileNames.length > 0 ? fileNames[0] : defaultFileName(language)
  const code = fileNames.length > 0 ? (files[fileName] || '') : ''
  const notes = draft.notes || ''
  const reviewComments = Array.isArray(draft.reviewComments) ? draft.reviewComments : []
  const sections = draft.sections && typeof draft.sections === 'object' ? draft.sections : {}
  const savedAt = draft.savedAt || ''
  return { fileName, code, notes, language, reviewComments, sections, savedAt }
}

export function syncDraftNotes(localDraft, savedNotes = '') {
  if (localDraft.notesEdited && localDraft.notes !== savedNotes) return localDraft
  return { ...localDraft, notes: savedNotes, notesEdited: false }
}

export function draftNotesPayload(draft) {
  return draft.notesEdited ? { notes: draft.notes } : {}
}

export async function copyInterviewId(clipboard, id) {
  if (typeof clipboard?.writeText !== 'function') return false
  await clipboard.writeText(id)
  return true
}

function stableEqual(a, b) {
  return JSON.stringify(a) === JSON.stringify(b)
}

export function formatDraftStatus(localDraft, round) {
  const server = extractRoundSnapshot(round)
  const local = localDraft || server
  const primitive = round && round.primitive ? round.primitive : ''
  const isCode = primitive === 'code' || primitive === 'modeling'
  const isReview = primitive === 'review'
  const isDesign = primitive === 'design'

  let dirty = (local.notes || '') !== (server.notes || '') || (local.language || '') !== (server.language || '')
  if (isCode) {
    dirty = dirty || (local.code || '') !== (server.code || '') || (local.fileName || '') !== (server.fileName || '')
  }
  if (isReview) {
    dirty = dirty || !stableEqual(local.reviewComments || [], server.reviewComments || [])
  }
  if (isDesign) {
    const localSections = local.sections || {}
    const keys = new Set([...Object.keys(localSections), ...Object.keys(server.sections)])
    dirty = dirty || Array.from(keys).some((key) => (localSections[key] || '') !== (server.sections[key] || ''))
  }

  if (dirty) {
    return {
      dirty: true,
      label: server.savedAt ? `Unsaved changes (last saved: ${server.savedAt})` : 'Unsaved changes'
    }
  }
  if (server.savedAt) {
    return {
      dirty: false,
      label: `Saved at ${server.savedAt}`
    }
  }
  return {
    dirty: false,
    label: 'Not saved yet'
  }
}

export function buildInitialRatingValues(round) {
  const rating = round && round.rating ? round.rating : null
  const dims = rating && rating.dimensions ? rating.dimensions : {}
  return {
    outcome: typeof dims.outcome === 'number' ? dims.outcome : '',
    reasoning: typeof dims.reasoning === 'number' ? dims.reasoning : '',
    verification: typeof dims.verification === 'number' ? dims.verification : '',
    notes: rating && rating.notes ? rating.notes : ''
  }
}

export function validateRatingForm(form) {
  const fields = ['outcome', 'reasoning', 'verification']
  for (let i = 0; i < fields.length; i += 1) {
    const key = fields[i]
    const raw = form ? form[key] : ''
    if (raw === '' || raw === null || raw === undefined) {
      return { valid: false, error: 'Select a 0-4 score for Outcome, Reasoning, and Verification before saving.' }
    }
    const num = Number(raw)
    if (!Number.isInteger(num) || num < 0 || num > 4) {
      return { valid: false, error: 'Each rating dimension must be a whole number from 0 to 4.' }
    }
  }
  return { valid: true, error: '' }
}

export function formatScoreSourceLabel(source) {
  if (source === 'human') return 'Human rating'
  if (source === 'llm') return 'AI review'
  if (source === 'auto' || source === 'automated' || source === 'judge') return 'Automated grading'
  if (!source || source === 'none') return 'Not scored'
  return String(source)
}

export function getCandidateReportScores(report) {
  const scores = report && report.candidateView && Array.isArray(report.candidateView.scores)
    ? report.candidateView.scores
    : []
  return scores.filter((item) => item && typeof item === 'object').map((item) => ({
    round: typeof item.round === 'string' ? item.round : 'Round',
    roundScore: typeof item.roundScore === 'number' ? item.roundScore : null,
    complete: Boolean(item.complete)
  }))
}

export function hasActiveInterviewRound(session) {
  return Boolean(
    session &&
    Array.isArray(session.rounds) &&
    session.rounds.some((r) => r && r.status === 'active')
  )
}

export function confirmExitInterview(hasActiveRound, confirmFn) {
  if (!hasActiveRound) return true
  if (typeof confirmFn !== 'function') return true
  return Boolean(confirmFn('A round timer is active. Leave Interview Mode? The server clock keeps running.'))
}

export function RunOutputCard({ runResult, stale, theme }) {
  if (!runResult) return null
  const statusText = {
    Accepted: 'Run completed',
    Rejected: 'Run failed',
    'Time Limit Exceeded': 'Run timed out',
    Error: 'Run failed'
  }
  const status = Object.hasOwn(statusText, runResult.verdict) ? statusText[runResult.verdict] : 'Run output'
  return (
    <div style={{
      padding: '12px',
      borderRadius: '6px',
      border: `1px solid ${stale ? (theme.warning || theme.border) : theme.border}`,
      backgroundColor: theme.codeBackground,
      fontFamily: '"SF Mono", Monaco, Consolas, monospace',
      fontSize: '12px'
    }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '8px', marginBottom: '8px' }}>
        <span style={{ fontWeight: '700', color: theme.text }}>
          {status} (not graded)
        </span>
        {stale && (
          <span style={{
            padding: '2px 8px',
            borderRadius: '9999px',
            fontSize: '11px',
            fontWeight: '600',
            backgroundColor: theme.background,
            border: `1px solid ${theme.warning || theme.border}`,
            color: theme.warning || theme.text
          }}>
            Stale output - code, language, or input changed
          </span>
        )}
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
  )
}

export function FinishConfirmationBar({ roundTitle, busy, onConfirm, onCancel, theme, buttonStyle }) {
  return (
    <div role="alertdialog" aria-label={`Confirm finish for ${roundTitle || 'round'}`} style={{
      padding: '12px',
      borderRadius: '6px',
      border: `1px solid ${theme.error || theme.border}`,
      backgroundColor: theme.background,
      display: 'flex',
      justifyContent: 'space-between',
      alignItems: 'center',
      flexWrap: 'wrap',
      gap: '10px',
      fontSize: '13px'
    }}>
      <span style={{ color: theme.text }}>
        Finish <strong>{roundTitle || 'this round'}</strong> now? Confirming submits your current edits. If time runs out first, the server freezes your last saved draft.
      </span>
      <div style={{ display: 'flex', gap: '8px' }}>
        <button
          type="button"
          onClick={onCancel}
          disabled={busy}
          style={buttonStyle('secondary', busy)}
        >
          Cancel
        </button>
        <button
          type="button"
          onClick={onConfirm}
          disabled={busy}
          style={buttonStyle('danger', busy)}
        >
          {busy ? 'Finishing...' : 'Confirm Finish'}
        </button>
      </div>
    </div>
  )
}

export function TrackCardList({ tracks, selectedTrackId, isDarkMode, disabled, onSelectTrack, theme }) {
  return (
    <div style={{
      display: 'grid',
      gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))',
      gap: '12px',
      marginBottom: '18px'
    }}>
      {tracks.map((track) => {
        const isSelected = track.id === selectedTrackId
        const roundCount = Array.isArray(track.rounds) ? track.rounds.length : 0
        return (
          <button
            key={track.id}
            type="button"
            aria-pressed={isSelected}
            disabled={disabled}
            onClick={() => onSelectTrack(track.id)}
            style={{
              padding: '16px',
              borderRadius: '8px',
              border: `2px solid ${isSelected ? theme.primary : theme.border}`,
              backgroundColor: isSelected ? (isDarkMode ? 'rgba(59, 130, 246, 0.1)' : '#EFF6FF') : theme.surface,
              cursor: disabled ? 'not-allowed' : 'pointer',
              textAlign: 'left',
              color: theme.text,
              fontFamily: 'inherit',
              width: '100%'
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
          </button>
        )
      })}
    </div>
  )
}

export function RoundNavList({ rounds, selectedRoundId, remainingByRound, isDarkMode, onSelectRound, badgeStyle, formatSeconds, theme }) {
  return (
    <nav aria-label="Interview rounds" style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
      {rounds.map((r) => {
        const isSelected = selectedRoundId === r.id
        const rem = typeof remainingByRound[r.id] === 'number'
          ? remainingByRound[r.id]
          : Math.max(0, Math.floor(r.remainingSeconds || 0))
        const timeUp = r.status === 'active' && rem === 0
        return (
          <button
            key={r.id}
            type="button"
            aria-current={isSelected ? 'step' : undefined}
            onClick={() => onSelectRound(r.id)}
            style={{
              padding: '12px',
              borderRadius: '8px',
              border: `2px solid ${isSelected ? theme.primary : theme.border}`,
              backgroundColor: isSelected ? (isDarkMode ? 'rgba(59, 130, 246, 0.1)' : '#EFF6FF') : theme.surface,
              cursor: 'pointer',
              textAlign: 'left',
              color: theme.text,
              fontFamily: 'inherit',
              width: '100%'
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
          </button>
        )
      })}
    </nav>
  )
}

export function InterviewReportView({ report, isDarkMode, busyAction, onLoadReport, onPublishReport, theme, buttonStyle }) {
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
  const isCandidateView = !Array.isArray(report.rounds)
  const candidateScores = getCandidateReportScores(report)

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
            {!isCandidateView && typeof report.total === 'number' && (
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
            onClick={onLoadReport}
            disabled={Boolean(busyAction)}
            style={buttonStyle('secondary', Boolean(busyAction))}
          >
            Refresh Report
          </button>
          {!isCandidateView && (
            <button
              type="button"
              onClick={onPublishReport}
              disabled={Boolean(busyAction) || Boolean(report.published)}
              style={buttonStyle('primary', Boolean(busyAction) || Boolean(report.published))}
            >
              {report.published ? 'Published' : (busyAction === 'publish' ? 'Publishing...' : 'Publish')}
            </button>
          )}
        </div>
      </div>

      {!isCandidateView && pendingList.length > 0 && (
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

      {isCandidateView ? (
        <div style={{ overflowX: 'auto' }}>
          {candidateScores.length === 0 ? (
            <div style={{ fontSize: '13px', color: theme.textSecondary }}>
              No published round scores yet.
            </div>
          ) : (
            <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '13px' }}>
              <thead>
                <tr style={{ borderBottom: `1px solid ${theme.border}`, textAlign: 'left', color: theme.textSecondary }}>
                  <th style={{ padding: '8px' }}>Round</th>
                  <th style={{ padding: '8px' }}>Round Score</th>
                  <th style={{ padding: '8px' }}>State</th>
                </tr>
              </thead>
              <tbody>
                {candidateScores.map((s, idx) => (
                  <tr key={`candidate-score-${idx}`} style={{ borderBottom: `1px solid ${theme.border}` }}>
                    <td style={{ padding: '8px', fontWeight: '600' }}>{s.round}</td>
                    <td style={{ padding: '8px', fontWeight: '600' }}>
                      {s.complete && typeof s.roundScore === 'number' ? s.roundScore.toFixed(2) : (typeof s.roundScore === 'number' && s.roundScore > 0 ? s.roundScore.toFixed(2) : '-')}
                    </td>
                    <td style={{ padding: '8px' }}>{s.complete ? 'Complete' : 'Pending'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      ) : (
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
              {reportRounds.map((r, idx) => {
                const scored = r.complete || (r.source && r.source !== 'none')
                return (
                  <tr key={r.id || `report-round-${idx}`} style={{ borderBottom: `1px solid ${theme.border}` }}>
                    <td style={{ padding: '8px', fontWeight: '600' }}>{r.title}</td>
                    <td style={{ padding: '8px' }}>{r.weight}</td>
                    <td style={{ padding: '8px' }}>{scored && typeof r.outcome === 'number' ? r.outcome.toFixed(2) : '-'}</td>
                    <td style={{ padding: '8px' }}>{scored && typeof r.reasoning === 'number' ? r.reasoning.toFixed(2) : '-'}</td>
                    <td style={{ padding: '8px' }}>{scored && typeof r.verification === 'number' ? r.verification.toFixed(2) : '-'}</td>
                    <td style={{ padding: '8px', fontWeight: '600' }}>{scored && typeof r.roundScore === 'number' ? r.roundScore.toFixed(2) : '-'}</td>
                    <td style={{ padding: '8px' }}>{formatScoreSourceLabel(r.source)}</td>
                    <td style={{ padding: '8px' }}>{r.complete ? 'Complete' : 'Pending'}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}

      {!isCandidateView && reportRounds.some((r) => r.llmReview) && (
        <div style={{
          padding: '12px',
          borderRadius: '6px',
          border: `1px solid ${theme.border}`,
          backgroundColor: theme.background
        }}>
          <div style={{ fontSize: '13px', fontWeight: '700', marginBottom: '8px' }}>
            AI (LLM) Review vs Human Rating
          </div>
          {reportRounds.filter((r) => r.llmReview).map((r) => (
            <div key={`aid-${r.id}`} style={{ marginBottom: '10px', fontSize: '12px' }}>
              <div style={{ fontWeight: '600', marginBottom: '2px' }}>
                {r.title} <span style={{ fontWeight: '400', color: theme.textSecondary }}>(Scored by: {formatScoreSourceLabel(r.source)})</span>
              </div>
              <div style={{ color: theme.textSecondary }}>
                AI feedback: reasoning {r.llmReview.dimensions ? r.llmReview.dimensions.reasoning : '-'},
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
                  Human rating: reasoning {typeof r.reasoning === 'number' ? r.reasoning.toFixed(2) : '-'}, verification {typeof r.verification === 'number' ? r.verification.toFixed(2) : '-'}
                  {r.notes ? ` - ${r.notes}` : ''}
                </div>
              ) : (
                <div style={{ color: theme.textSecondary, marginTop: '2px' }}>
                  No human rating yet.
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
