import React, { useState } from 'react'

export default function LocalPairing({
  authorized,
  busy,
  onPair,
  onSignOut,
  theme,
  inputStyle,
  buttonStyle
}) {
  const [setupCode, setSetupCode] = useState('')

  if (authorized) {
    return (
      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
        <span style={{ fontSize: '12px', color: theme.success, fontWeight: '600' }}>
          Browser paired
        </span>
        <button
          type="button"
          onClick={onSignOut}
          disabled={busy}
          style={buttonStyle('secondary', busy)}
        >
          Sign out
        </button>
      </div>
    )
  }

  const handleSubmit = (e) => {
    e.preventDefault()
    const code = setupCode.trim()
    if (!code || busy) return
    setSetupCode('')
    onPair(code)
  }

  return (
    <form onSubmit={handleSubmit} style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
      <label htmlFor="cq-setup-code" style={{ fontSize: '12px', color: theme.textSecondary }}>
        Setup code
      </label>
      <input
        id="cq-setup-code"
        type="password"
        value={setupCode}
        onChange={(e) => setSetupCode(e.target.value)}
        placeholder="Run make setup-code"
        autoComplete="off"
        spellCheck={false}
        style={{ ...inputStyle, width: '190px' }}
      />
      <button
        type="submit"
        disabled={busy || !setupCode.trim()}
        style={buttonStyle('secondary', busy || !setupCode.trim())}
      >
        {busy ? 'Pairing...' : 'Pair browser'}
      </button>
    </form>
  )
}
