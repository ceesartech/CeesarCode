const SUPPORTED_TRACKS = [
  {
    id: 'mle',
    title: 'Machine Learning Engineering',
    description: 'Modeling, ML systems, and production engineering rounds.'
  },
  {
    id: 'quant-dev',
    title: 'Quant Development',
    description: 'Low-latency systems, numerical implementation, and correctness.'
  },
  {
    id: 'quant-research',
    title: 'Quant Research',
    description: 'Statistical reasoning, mathematical modeling, and data analysis.'
  },
  {
    id: 'swe',
    title: 'Software Engineering',
    description: 'Algorithms, system design, and code review rounds.'
  }
]

export default function HomePage({
  theme,
  isDarkMode,
  onToggleTheme
}) {
  const cssVars = {
    '--cq-bg': theme.background,
    '--cq-surface': theme.surface,
    '--cq-text': theme.text,
    '--cq-text-secondary': theme.textSecondary,
    '--cq-border': theme.border,
    '--cq-primary': theme.primary,
    '--cq-accent': theme.accent,
    backgroundColor: theme.background,
    color: theme.text
  }

  return (
    <div className="cq-home" style={cssVars}>
      <header className="cq-home-header">
        <div className="cq-home-brand">
          <svg
            width="36"
            height="36"
            viewBox="0 0 40 40"
            fill="none"
            aria-hidden="true"
          >
            <circle cx="20" cy="20" r="18" fill={theme.primary} />
            <path
              d="M 20 12 C 15 12 12 15 12 20 C 12 25 15 28 20 28"
              stroke="white"
              strokeWidth="2.5"
              strokeLinecap="round"
              fill="none"
            />
            <path
              d="M 26 14 L 24 16 L 26 18"
              stroke="white"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              fill="none"
            />
            <path
              d="M 14 22 L 16 24 L 14 26"
              stroke="white"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              fill="none"
            />
          </svg>
          <div className="cq-home-brand-text">
            <span className="cq-home-brand-title">CeesarCode</span>
            <span className="cq-home-brand-subtitle">Technical Interview Practice</span>
          </div>
        </div>

        <button
          type="button"
          className="cq-home-theme-btn cq-home-focusable"
          onClick={onToggleTheme}
          aria-label={isDarkMode ? 'Switch to light mode' : 'Switch to dark mode'}
        >
          {isDarkMode ? 'Light mode' : 'Dark mode'}
        </button>
      </header>

      <main className="cq-home-main">
        <section className="cq-home-hero" aria-labelledby="cq-home-heading">
          <h1 id="cq-home-heading" className="cq-home-title">
            Practice for your next technical interview
          </h1>
          <p className="cq-home-lead">
            Run a timed interview with a question pool, or solve coding problems at your own pace.
          </p>

          <div className="cq-home-actions">
            <a href="#interview" className="cq-home-action-card cq-home-action-primary cq-home-focusable">
              <span className="cq-home-action-label">Start an interview</span>
              <span className="cq-home-action-desc">Choose a track and work through timed rounds.</span>
            </a>
            <a href="#practice" className="cq-home-action-card cq-home-focusable">
              <span className="cq-home-action-label">Browse practice problems</span>
              <span className="cq-home-action-desc">Use the problem bank and code editor. No key needed.</span>
            </a>
          </div>
          <a href="#resume-interview" className="cq-home-resume cq-home-focusable">Open an existing interview</a>
        </section>

        <section className="cq-home-tracks-section" aria-labelledby="cq-tracks-heading">
          <h2 id="cq-tracks-heading" className="cq-home-section-heading">
            Supported interview tracks
          </h2>
          <ul className="cq-home-tracks-grid">
            {SUPPORTED_TRACKS.map((track) => (
              <li key={track.id} className="cq-home-track-card">
                <h3 className="cq-home-track-title">{track.title}</h3>
                <p className="cq-home-track-desc">{track.description}</p>
              </li>
            ))}
          </ul>
        </section>
      </main>
    </div>
  )
}
