export function normalizeProblemType(problem) {
  const raw = (problem?.Type ?? problem?.type ?? '').toString().trim().toLowerCase()
  if (raw === 'system_design') return 'system_design'
  if (raw === 'draft') return 'draft'
  return 'coding'
}

export function isDraftProblem(problem) {
  return normalizeProblemType(problem) === 'draft'
}

export function isSystemDesignProblem(problem) {
  return normalizeProblemType(problem) === 'system_design'
}

export function isLearnerCatalogProblem(problem) {
  return !isDraftProblem(problem)
}

export function getProblemId(problem) {
  return problem?.ID || problem?.id || ''
}

export function getProblemTitle(problem) {
  return problem?.Title || problem?.title || getProblemId(problem) || 'Untitled problem'
}

export function getProblemHref(problemId) {
  return `#problem=${encodeURIComponent(problemId)}`
}

export function filterAndSortCatalogProblems(problems, options = {}) {
  const {
    searchQuery = '',
    sortOrder = 'title-asc',
    problemType = 'all',
    includeDrafts = false
  } = options

  const list = Array.isArray(problems) ? problems : []
  const query = searchQuery.toLowerCase().trim()
  const filtered = list.filter((problem) => {
    if (!includeDrafts && !isLearnerCatalogProblem(problem)) return false
    if (problemType !== 'all' && normalizeProblemType(problem) !== problemType) return false
    return !query || getProblemTitle(problem).toLowerCase().includes(query) || getProblemId(problem).toLowerCase().includes(query)
  })

  if (sortOrder === 'title-asc' || sortOrder === 'title-desc') {
    filtered.sort((a, b) => {
      const titleA = getProblemTitle(a).toLowerCase()
      const titleB = getProblemTitle(b).toLowerCase()
      const cmp = titleA.localeCompare(titleB)
      return sortOrder === 'title-asc' ? cmp : -cmp
    })
  }

  return filtered
}

export default function PracticeCatalog({
  theme,
  titleRef,
  problems = [],
  status = 'ready',
  errorMessage = null,
  searchQuery = '',
  sortOrder = 'title-asc',
  problemType = 'all',
  onSearchChange,
  onSortChange,
  onProblemTypeChange,
  onRetry,
  showAuthoringControls = false,
  isAuthoringMode = false,
  onToggleAuthoringMode,
  onDeleteProblem,
  onClearAll,
  onCleanAI
}) {
  const cssVars = {
    '--cq-bg': theme.background,
    '--cq-surface': theme.surface,
    '--cq-text': theme.text,
    '--cq-text-secondary': theme.textSecondary,
    '--cq-border': theme.border,
    '--cq-primary': theme.primary,
    '--cq-accent': theme.accent,
    '--cq-error': theme.error || '#EF4444'
  }

  const includeDrafts = Boolean(showAuthoringControls && isAuthoringMode)
  const catalogBase = Array.isArray(problems)
    ? (includeDrafts ? problems : problems.filter(isLearnerCatalogProblem))
    : []
  const filteredProblems = filterAndSortCatalogProblems(problems, {
    searchQuery,
    sortOrder,
    problemType,
    includeDrafts
  })

  return (
    <main className="cq-practice-catalog" style={cssVars}>
      <div className="cq-practice-header">
        <div>
          <h1 ref={titleRef} tabIndex={-1} className="cq-practice-title">Practice Library</h1>
          <p className="cq-practice-subtitle">
            Browse coding and system design prompts. No API key required.
          </p>
        </div>
        <div className="cq-practice-header-actions">
          <a className="cq-practice-return-link" href="#home">
            Back to Home
          </a>
          {showAuthoringControls && onToggleAuthoringMode && (
            <button
              type="button"
              className="cq-practice-btn"
              onClick={onToggleAuthoringMode}
            >
              {isAuthoringMode ? 'Exit authoring view' : 'Manage problems'}
            </button>
          )}
        </div>
      </div>

      {includeDrafts && (
        <div className="cq-practice-authoring-bar" role="region" aria-label="Authoring management">
          <span className="cq-practice-label">
            Authoring management enabled (drafts and delete controls visible)
          </span>
          <div className="cq-practice-authoring-actions">
            {onCleanAI && (
              <button
                type="button"
                className="cq-practice-btn"
                onClick={onCleanAI}
              >
                Clean AI
              </button>
            )}
            {onClearAll && (
              <button
                type="button"
                className="cq-practice-btn cq-practice-btn-danger"
                onClick={onClearAll}
              >
                Clear All
              </button>
            )}
          </div>
        </div>
      )}

      <div className="cq-practice-controls">
        <div className="cq-practice-field">
          <label className="cq-practice-label" htmlFor="practice-search">
            Search problems
          </label>
          <div className="cq-practice-input-wrap">
            <input
              id="practice-search"
              className="cq-practice-input"
              type="search"
              value={searchQuery}
              onChange={(e) => onSearchChange && onSearchChange(e.target.value)}
              placeholder="Search by title..."
            />
            {searchQuery && (
              <button
                type="button"
                className="cq-practice-btn"
                onClick={() => onSearchChange && onSearchChange('')}
              >
                Clear
              </button>
            )}
          </div>
        </div>

        <div className="cq-practice-field">
          <label className="cq-practice-label" htmlFor="practice-type">Problem type</label>
          <select
            id="practice-type"
            className="cq-practice-select"
            value={problemType}
            onChange={(event) => onProblemTypeChange?.(event.target.value)}
          >
            <option value="all">All types</option>
            <option value="coding">Coding</option>
            <option value="system_design">System Design</option>
          </select>
        </div>

        <div className="cq-practice-field">
          <label className="cq-practice-label" htmlFor="practice-sort">
            Sort by title
          </label>
          <select
            id="practice-sort"
            className="cq-practice-select"
            value={sortOrder}
            onChange={(e) => onSortChange && onSortChange(e.target.value)}
          >
            <option value="title-asc">Title (A-Z)</option>
            <option value="title-desc">Title (Z-A)</option>
            <option value="default">Default order</option>
          </select>
        </div>

        <div className="cq-practice-count" aria-live="polite">
          {status === 'ready'
            ? `${filteredProblems.length} of ${catalogBase.length} ${catalogBase.length === 1 ? 'problem' : 'problems'}`
            : ' '}
        </div>
      </div>

      {status === 'loading' ? (
        <div className="cq-practice-state" role="status">
          <p className="cq-practice-state-title">Loading practice problems...</p>
          <p className="cq-practice-state-body">Fetching the practice catalog.</p>
        </div>
      ) : status === 'error' ? (
        <div className="cq-practice-state" role="alert">
          <p className="cq-practice-state-title">Unable to load practice problems</p>
          <p className="cq-practice-state-body">
            {errorMessage || 'Failed to load practice problems.'}
          </p>
          {onRetry && (
            <button
              type="button"
              className="cq-practice-btn cq-practice-btn-primary"
              onClick={onRetry}
            >
              Retry
            </button>
          )}
        </div>
      ) : catalogBase.length === 0 ? (
        <div className="cq-practice-state">
          <p className="cq-practice-state-title">No practice problems available</p>
          <p className="cq-practice-state-body">
            The practice library does not have any published problems yet.
          </p>
        </div>
      ) : filteredProblems.length === 0 ? (
        <div className="cq-practice-state">
          <p className="cq-practice-state-title">
            {searchQuery.trim() ? `No problems found matching "${searchQuery.trim()}"` : 'No problems of this type'}
          </p>
          <p className="cq-practice-state-body">
            Try another title or problem type.
          </p>
          <button
            type="button"
            className="cq-practice-btn cq-practice-btn-primary"
            onClick={() => {
              onSearchChange?.('')
              onProblemTypeChange?.('all')
            }}
          >
            {problemType === 'all' ? 'Clear search' : 'Reset filters'}
          </button>
        </div>
      ) : (
        <ul className="cq-practice-grid">
          {filteredProblems.map((problem) => {
            const id = getProblemId(problem)
            const title = getProblemTitle(problem)
            const type = normalizeProblemType(problem)
            const languages = problem.Languages || problem.languages || []
            const isMultiPart = Boolean(problem.IsMultiPart || problem.isMultiPart)
            const parts = problem.Parts || problem.parts || []

            return (
              <li key={id} className="cq-practice-card">
                <div>
                  <a className="cq-practice-card-link" href={getProblemHref(id)}>
                    {title}
                  </a>
                </div>
                <div className="cq-practice-badges">
                  {type === 'system_design' ? (
                    <>
                      <span className="cq-practice-badge cq-practice-badge-design">
                        System Design
                      </span>
                      <span className="cq-practice-badge">Ungraded</span>
                    </>
                  ) : type === 'draft' ? (
                    <>
                      <span className="cq-practice-badge cq-practice-badge-draft">
                        Draft
                      </span>
                      <span className="cq-practice-badge">Ungraded</span>
                    </>
                  ) : (
                    <span className="cq-practice-badge cq-practice-badge-coding">
                      Coding
                    </span>
                  )}
                  {isMultiPart && parts.length > 0 && (
                    <span className="cq-practice-badge">
                      Multi-Part ({parts.length + 1})
                    </span>
                  )}
                </div>
                <div className="cq-practice-card-footer">
                  <span>
                    {type === 'system_design'
                      ? 'Architecture canvas'
                      : `${languages.length} ${languages.length === 1 ? 'language' : 'languages'}`}
                  </span>
                  {includeDrafts && onDeleteProblem && (
                    <button
                      type="button"
                      className="cq-practice-btn cq-practice-btn-danger"
                      onClick={() => onDeleteProblem(id, title)}
                    >
                      Delete
                    </button>
                  )}
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </main>
  )
}
