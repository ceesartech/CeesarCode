import React from 'react'

const RESEARCH_TRACKS = [
  { id: 'swe', label: 'Software Engineering' },
  { id: 'mle', label: 'Machine Learning Engineering' },
  { id: 'quant-dev', label: 'Quant Developer' },
  { id: 'quant-research', label: 'Quant Researcher' }
]

const RESEARCH_LEVELS = [
  { id: 'junior', label: 'Junior' },
  { id: 'mid', label: 'Mid' },
  { id: 'senior', label: 'Senior' }
]

export default function ResearchQuestionDraft({
  theme,
  inputStyle,
  buttonStyle,
  canConfigureLLM,
  interviewerAuthRequired,
  searchConfigured,
  modelReady,
  researchForm,
  onChangeForm,
  onGenerate,
  onClear,
  busy,
  disabled,
  preview
}) {
  const canGenerate = canConfigureLLM && interviewerAuthRequired && searchConfigured && modelReady && !busy && !disabled
  let unavailableReason = ''
  if (!interviewerAuthRequired) unavailableReason = 'Research requires interviewer access. For local Docker, use make start and open the HTTPS app.'
  else if (!canConfigureLLM) unavailableReason = 'Sign in as the interviewer above to generate a researched draft.'
  else if (!searchConfigured) unavailableReason = 'Web search is not configured. Set TAVILY_API_KEY on the server and restart it.'
  else if (!modelReady) unavailableReason = 'Choose a model and enter its provider key above, or use a server-configured key.'
  const sources = Array.isArray(preview?.sources) ? preview.sources : []
  const draft = preview?.draft || null
  const privateTests = Array.isArray(draft?.privateTests) ? draft.privateTests : []

  return (
    <div style={{
      padding: '16px',
      borderRadius: '8px',
      border: `1px solid ${theme.border}`,
      backgroundColor: theme.surface,
      display: 'flex',
      flexDirection: 'column',
      gap: '12px'
    }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
        <div>
          <div style={{ fontSize: '15px', fontWeight: '700', marginBottom: '4px' }}>
            Researched Coding Draft (Preview)
          </div>
          <div style={{ fontSize: '12px', color: theme.textSecondary }}>
            Tavily finds public sources. Your selected model writes the draft. The preview is not saved to a pool or auto-graded.
          </div>
        </div>
        <span style={{
          fontSize: '11px',
          fontWeight: '700',
          padding: '3px 8px',
          borderRadius: '999px',
          border: `1px solid ${theme.warning}`,
          color: theme.warning
        }}>
          Practice only
        </span>
      </div>

      {unavailableReason && (
        <div style={{
          fontSize: '12px',
          padding: '8px 10px',
          borderRadius: '6px',
          border: `1px solid ${theme.border}`,
          backgroundColor: theme.background,
          color: theme.textSecondary
        }}>
          {unavailableReason}
        </div>
      )}

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: '10px' }}>
        <div>
          <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>
            Track
          </label>
          <select
            aria-label="Research track"
            value={researchForm.track}
            onChange={(e) => onChangeForm({ ...researchForm, track: e.target.value })}
            disabled={busy || disabled}
            style={inputStyle}
          >
            {RESEARCH_TRACKS.map((t) => (
              <option key={t.id} value={t.id}>{t.label}</option>
            ))}
          </select>
        </div>
        <div>
          <label style={{ display: 'block', fontSize: '12px', fontWeight: '600', marginBottom: '4px', color: theme.textSecondary }}>
            Level
          </label>
          <select
            aria-label="Research level"
            value={researchForm.level}
            onChange={(e) => onChangeForm({ ...researchForm, level: e.target.value })}
            disabled={busy || disabled}
            style={inputStyle}
          >
            {RESEARCH_LEVELS.map((lvl) => (
              <option key={lvl.id} value={lvl.id}>{lvl.label}</option>
            ))}
          </select>
        </div>
      </div>

      <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
        <button
          type="button"
          onClick={onGenerate}
          disabled={!canGenerate}
          style={buttonStyle('primary', !canGenerate)}
        >
          {busy ? 'Researching...' : 'Generate researched draft'}
        </button>
        {preview && (
          <button
            type="button"
            onClick={onClear}
            disabled={busy}
            style={buttonStyle('secondary', busy)}
          >
            Clear preview
          </button>
        )}
      </div>

      {draft && (
        <div style={{
          padding: '14px',
          borderRadius: '8px',
          border: `1px solid ${theme.border}`,
          backgroundColor: theme.background,
          display: 'flex',
          flexDirection: 'column',
          gap: '10px'
        }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', gap: '8px', flexWrap: 'wrap', alignItems: 'center' }}>
            <div style={{ fontSize: '15px', fontWeight: '700' }}>{draft.title}</div>
            <div style={{ fontSize: '12px', color: theme.textSecondary }}>
              {draft.track} · {draft.difficulty} · {draft.skill} · <strong>Practice only</strong>
            </div>
          </div>

          <div style={{ fontSize: '13px', whiteSpace: 'pre-wrap', lineHeight: 1.5 }}>{draft.statement}</div>

          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '10px' }}>
            <div>
              <div style={{ fontSize: '12px', fontWeight: '700', marginBottom: '4px', color: theme.textSecondary }}>Input format</div>
              <div style={{ fontSize: '12px', whiteSpace: 'pre-wrap' }}>{draft.inputFormat}</div>
            </div>
            <div>
              <div style={{ fontSize: '12px', fontWeight: '700', marginBottom: '4px', color: theme.textSecondary }}>Output format</div>
              <div style={{ fontSize: '12px', whiteSpace: 'pre-wrap' }}>{draft.outputFormat}</div>
            </div>
          </div>

          {Array.isArray(draft.constraints) && draft.constraints.length > 0 && (
            <div>
              <div style={{ fontSize: '12px', fontWeight: '700', marginBottom: '4px', color: theme.textSecondary }}>Constraints</div>
              <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '12px' }}>
                {draft.constraints.map((c, idx) => <li key={idx}>{c}</li>)}
              </ul>
            </div>
          )}

          {Array.isArray(draft.rubric) && draft.rubric.length > 0 && (
            <div>
              <div style={{ fontSize: '12px', fontWeight: '700', marginBottom: '4px', color: theme.textSecondary }}>Rubric</div>
              <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '12px' }}>
                {draft.rubric.map((r, idx) => <li key={idx}>{r}</li>)}
              </ul>
            </div>
          )}

          {draft.example && (
            <div style={{
              padding: '10px',
              borderRadius: '6px',
              backgroundColor: theme.codeBackground,
              border: `1px solid ${theme.border}`
            }}>
              <div style={{ fontSize: '12px', fontWeight: '700', marginBottom: '6px' }}>
                Worked Example (Practice only)
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(200px, 1fr))', gap: '8px', fontSize: '12px' }}>
                <div>
                  <div style={{ color: theme.textSecondary, marginBottom: '2px' }}>Input</div>
                  <pre style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{draft.example.input}</pre>
                </div>
                <div>
                  <div style={{ color: theme.textSecondary, marginBottom: '2px' }}>Output</div>
                  <pre style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{draft.example.output}</pre>
                </div>
              </div>
            </div>
          )}

          {privateTests.length > 0 && (
            <details style={{
              padding: '10px',
              borderRadius: '6px',
              backgroundColor: theme.codeBackground,
              border: `1px solid ${theme.border}`
            }}>
              <summary style={{ cursor: 'pointer', fontSize: '12px', fontWeight: '700' }}>
                Private test drafts ({privateTests.length}) - Practice only (unverified)
              </summary>
              <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', marginTop: '8px' }}>
                {privateTests.map((tc, idx) => (
                  <div key={idx} style={{ padding: '8px', borderRadius: '4px', border: `1px solid ${theme.border}`, backgroundColor: theme.background, fontSize: '12px' }}>
                    <div style={{ fontWeight: '600', marginBottom: '4px' }}>Case {idx + 1}: {tc.reason}</div>
                    <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: '8px' }}>
                      <div>
                        <div style={{ color: theme.textSecondary }}>Input</div>
                        <pre style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{tc.input}</pre>
                      </div>
                      <div>
                        <div style={{ color: theme.textSecondary }}>Proposed output</div>
                        <pre style={{ margin: 0, whiteSpace: 'pre-wrap' }}>{tc.output}</pre>
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            </details>
          )}

          {sources.length > 0 && (
            <div>
              <div style={{ fontSize: '12px', fontWeight: '700', marginBottom: '4px', color: theme.textSecondary }}>
                Sources {Array.isArray(draft.sourceIds) && draft.sourceIds.length > 0 ? `(cited: ${draft.sourceIds.join(', ')})` : ''}
              </div>
              <ul style={{ margin: 0, paddingLeft: '18px', fontSize: '12px' }}>
                {sources.map((src) => (
                  <li key={src.id}>
                    <strong>{src.id}:</strong>{' '}
                    {typeof src.url === 'string' && src.url.startsWith('https://') ? (
                      <a href={src.url} target="_blank" rel="noopener noreferrer" style={{ color: theme.primary }}>
                        {src.title || src.url}
                      </a>
                    ) : (
                      <span>{src.title || 'Invalid source URL'}</span>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
