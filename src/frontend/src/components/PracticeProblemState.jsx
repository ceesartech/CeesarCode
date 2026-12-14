export function canRunOrSubmitProblem(problem) {
  if (!problem) return false
  const raw = (problem.Type ?? problem.type ?? '').toString().trim().toLowerCase()
  if (raw === 'system_design' || raw === 'draft') {
    return false
  }
  return true
}

export default function PracticeProblemState({
  theme,
  status,
  problemId,
  errorMessage,
  onRetry
}) {
  if (status === 'draft-notice') {
    return (
      <div
        role="status"
        style={{
          padding: '10px 16px',
          backgroundColor: theme.surface,
          borderBottom: `1px solid ${theme.warning || '#F59E0B'}`,
          color: theme.text,
          fontSize: '13px',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: '12px',
          flexShrink: 0
        }}
      >
        <div>
          <strong>Draft problem:</strong> This prompt is in draft status and is not graded. Running and submitting are disabled.
        </div>
        <a
          href="#practice"
          style={{
            color: theme.primary,
            fontWeight: '600',
            textDecoration: 'none',
            whiteSpace: 'nowrap'
          }}
        >
          Browse problems
        </a>
      </div>
    )
  }

  if (status === 'not-found') {
    return (
      <div
        role="alert"
        style={{
          maxWidth: '560px',
          margin: '48px auto',
          padding: '32px 24px',
          borderRadius: '12px',
          border: `1px solid ${theme.border}`,
          backgroundColor: theme.surface,
          textAlign: 'center',
          color: theme.text
        }}
      >
        <h2 style={{ margin: '0 0 8px', fontSize: '20px', fontWeight: '600' }}>
          Problem not found
        </h2>
        <p style={{ margin: '0 0 20px', fontSize: '14px', color: theme.textSecondary }}>
          No practice problem matches "{problemId}".
        </p>
        <a
          href="#practice"
          style={{
            display: 'inline-block',
            padding: '8px 16px',
            borderRadius: '8px',
            backgroundColor: theme.primary,
            color: '#FFFFFF',
            textDecoration: 'none',
            fontSize: '13px',
            fontWeight: '600'
          }}
        >
          Back to Browse
        </a>
      </div>
    )
  }

  if (status === 'error') {
    return (
      <div
        role="alert"
        style={{
          maxWidth: '560px',
          margin: '48px auto',
          padding: '32px 24px',
          borderRadius: '12px',
          border: `1px solid ${theme.error || '#EF4444'}`,
          backgroundColor: theme.surface,
          textAlign: 'center',
          color: theme.text
        }}
      >
        <h2 style={{ margin: '0 0 8px', fontSize: '20px', fontWeight: '600' }}>
          Unable to load problem
        </h2>
        <p style={{ margin: '0 0 20px', fontSize: '14px', color: theme.textSecondary }}>
          {errorMessage || 'Failed to load problem details.'}
        </p>
        <div style={{ display: 'flex', justifyContent: 'center', gap: '12px', flexWrap: 'wrap' }}>
          {onRetry && (
            <button
              type="button"
              onClick={onRetry}
              style={{
                padding: '8px 16px',
                borderRadius: '8px',
                border: 'none',
                backgroundColor: theme.primary,
                color: '#FFFFFF',
                fontSize: '13px',
                fontWeight: '600',
                cursor: 'pointer'
              }}
            >
              Retry
            </button>
          )}
          <a
            href="#practice"
            style={{
              display: 'inline-block',
              padding: '8px 16px',
              borderRadius: '8px',
              border: `1px solid ${theme.border}`,
              backgroundColor: theme.background,
              color: theme.text,
              textDecoration: 'none',
              fontSize: '13px',
              fontWeight: '500'
            }}
          >
            Back to Browse
          </a>
        </div>
      </div>
    )
  }

  return null
}
