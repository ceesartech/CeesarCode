import React from 'react'

export function getRoundPublicExamples(round) {
  if (!round || round.status !== 'active' || !round.verifiedCodingPilot || !Array.isArray(round.publicExamples)) {
    return []
  }
  return round.publicExamples.filter(
    (ex) => ex && typeof ex === 'object' && typeof ex.stdin === 'string' && typeof ex.expectedStdout === 'string'
  )
}

export function resolveSampleLoad({
  currentStdin = '',
  sample,
  sampleIndex = 0,
  confirmOverwrite = false
}) {
  if (!sample || typeof sample.stdin !== 'string') {
    return {
      needsConfirmation: false,
      nextStdin: currentStdin,
      pendingIndex: null
    }
  }
  if (currentStdin && currentStdin !== sample.stdin && !confirmOverwrite) {
    return {
      needsConfirmation: true,
      nextStdin: currentStdin,
      pendingIndex: sampleIndex
    }
  }
  return {
    needsConfirmation: false,
    nextStdin: sample.stdin,
    pendingIndex: null
  }
}

export default function VerifiedCodingExamples({
  round,
  selectedIndex = 0,
  pendingOverwriteIndex = null,
  busy = false,
  onSelectIndex,
  onLoadSample,
  onConfirmOverwrite,
  onCancelOverwrite,
  theme,
  buttonStyle
}) {
  const examples = getRoundPublicExamples(round)
  if (examples.length === 0) return null

  const safeIndex = selectedIndex >= 0 && selectedIndex < examples.length ? selectedIndex : 0
  const selectedExample = examples[safeIndex]
  const showConfirm = pendingOverwriteIndex !== null && pendingOverwriteIndex >= 0 && pendingOverwriteIndex < examples.length

  return (
    <div style={{
      display: 'flex',
      flexDirection: 'column',
      gap: '8px',
      padding: '10px',
      borderRadius: '6px',
      border: `1px solid ${theme.border}`,
      backgroundColor: theme.codeBackground,
      fontSize: '12px'
    }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
        {examples.length > 1 ? (
          <label style={{ display: 'flex', alignItems: 'center', gap: '6px', color: theme.textSecondary }}>
            Sample:
            <select
              value={safeIndex}
              onChange={(e) => onSelectIndex && onSelectIndex(Number(e.target.value))}
              disabled={busy}
              style={{
                padding: '4px 8px',
                borderRadius: '6px',
                border: `1px solid ${theme.border}`,
                backgroundColor: theme.background,
                color: theme.text,
                fontSize: '12px'
              }}
            >
              {examples.map((_, idx) => (
                <option key={`example-${idx}`} value={idx}>Example {idx + 1}</option>
              ))}
            </select>
          </label>
        ) : (
          <span style={{ fontWeight: '600', color: theme.textSecondary }}>Example 1</span>
        )}

        <button
          type="button"
          onClick={() => onLoadSample && onLoadSample(safeIndex, selectedExample)}
          disabled={busy}
          style={buttonStyle('secondary', busy)}
        >
          Load sample input
        </button>
      </div>

      {showConfirm && (
        <div style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: '8px',
          flexWrap: 'wrap',
          padding: '8px',
          borderRadius: '6px',
          border: `1px solid ${theme.warning || theme.border}`,
          backgroundColor: theme.background
        }}>
          <span style={{ color: theme.text }}>
            Replace your current input with Example {pendingOverwriteIndex + 1}?
          </span>
          <div style={{ display: 'flex', gap: '6px' }}>
            <button
              type="button"
              onClick={() => onConfirmOverwrite && onConfirmOverwrite(pendingOverwriteIndex, examples[pendingOverwriteIndex])}
              disabled={busy}
              style={buttonStyle('danger', busy)}
            >
              Replace input
            </button>
            <button
              type="button"
              onClick={() => onCancelOverwrite && onCancelOverwrite()}
              disabled={busy}
              style={buttonStyle('secondary', busy)}
            >
              Keep current input
            </button>
          </div>
        </div>
      )}

      <div style={{ color: theme.textSecondary, lineHeight: '1.4' }}>
        Run executes only the input shown in the box above. Finish grades your submission against the private test suite.
      </div>

      <div>
        <div style={{ color: theme.textSecondary, marginBottom: '4px', fontWeight: '600' }}>
          Selected sample expected output (stdout)
        </div>
        <pre style={{
          margin: 0,
          padding: '8px',
          borderRadius: '6px',
          border: `1px solid ${theme.border}`,
          backgroundColor: theme.background,
          color: theme.text,
          fontFamily: '"SF Mono", Monaco, Consolas, monospace',
          fontSize: '12px',
          whiteSpace: 'pre-wrap',
          wordBreak: 'break-word'
        }}>
          {selectedExample.expectedStdout || '(empty)'}
        </pre>
      </div>
    </div>
  )
}
