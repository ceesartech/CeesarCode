import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { transformWithEsbuild } from 'vite'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { parseRouteFromHash, routeToHash } from '../src/appRoute.js'

const __dirname = dirname(fileURLToPath(import.meta.url))

async function loadComponent(relativePath) {
  const sourcePath = resolve(__dirname, relativePath)
  const source = readFileSync(sourcePath, 'utf8')
  const { code } = await transformWithEsbuild(source, sourcePath, {
    loader: 'jsx',
    jsx: 'transform',
    format: 'cjs'
  })
  const mod = { exports: {} }
  const fn = new Function('exports', 'module', 'React', code)
  fn(mod.exports, mod, React)
  return mod.exports
}

async function loadHomePageComponent() {
  const exports = await loadComponent('../src/components/HomePage.jsx')
  return exports.default
}

test('parseRouteFromHash resolves home for empty, root, and unknown hashes', () => {
  const home = { view: 'home', problemId: null, interviewIntent: null }
  assert.deepEqual(parseRouteFromHash(''), home)
  assert.deepEqual(parseRouteFromHash('#'), home)
  assert.deepEqual(parseRouteFromHash('#home'), home)
  assert.deepEqual(parseRouteFromHash(undefined), home)
  assert.deepEqual(parseRouteFromHash(null), home)
  assert.deepEqual(parseRouteFromHash('#unknown-section'), home)
})

test('parseRouteFromHash resolves interview, resume-interview, and practice hashes', () => {
  assert.deepEqual(parseRouteFromHash('#interview'), {
    view: 'interview',
    problemId: null,
    interviewIntent: 'start'
  })
  assert.deepEqual(parseRouteFromHash('#resume-interview'), {
    view: 'interview',
    problemId: null,
    interviewIntent: 'resume'
  })
  assert.deepEqual(parseRouteFromHash('#practice'), {
    view: 'practice',
    problemId: null,
    interviewIntent: null
  })
})

test('parseRouteFromHash decodes problem hashes including percent, spaces, Unicode, and legacy params', () => {
  assert.deepEqual(parseRouteFromHash('#problem=two-sum'), {
    view: 'practice',
    problemId: 'two-sum',
    interviewIntent: null
  })
  assert.deepEqual(parseRouteFromHash('#problem=hello%20world'), {
    view: 'practice',
    problemId: 'hello world',
    interviewIntent: null
  })
  assert.deepEqual(parseRouteFromHash('#problem=100%25%20fast'), {
    view: 'practice',
    problemId: '100% fast',
    interviewIntent: null
  })
  assert.deepEqual(parseRouteFromHash('#problem=%E2%9C%93%20caf%C3%A9'), {
    view: 'practice',
    problemId: '✓ café',
    interviewIntent: null
  })
  assert.deepEqual(parseRouteFromHash('#problem=two-sum&view=ide'), {
    view: 'practice',
    problemId: 'two-sum',
    interviewIntent: null
  })
})

test('parseRouteFromHash safely falls back to home on empty or malformed problem hashes', () => {
  const home = { view: 'home', problemId: null, interviewIntent: null }
  assert.deepEqual(parseRouteFromHash('#problem='), home)
  assert.deepEqual(parseRouteFromHash('#problem=&view=ide'), home)
  assert.deepEqual(parseRouteFromHash('#problem=%E0%A4%A'), home)
  assert.deepEqual(parseRouteFromHash('#problem=%ZZ'), home)
})

test('routeToHash formats canonical hashes and roundtrips with parseRouteFromHash', () => {
  const routes = [
    { view: 'home', problemId: null, interviewIntent: null },
    { view: 'interview', problemId: null, interviewIntent: 'start' },
    { view: 'interview', problemId: null, interviewIntent: 'resume' },
    { view: 'practice', problemId: null, interviewIntent: null },
    { view: 'practice', problemId: 'two-sum', interviewIntent: null },
    { view: 'practice', problemId: '100% ✓ café & graph=1', interviewIntent: null }
  ]

  assert.equal(routeToHash(routes[0]), '')
  assert.equal(routeToHash(routes[1]), '#interview')
  assert.equal(routeToHash(routes[2]), '#resume-interview')
  assert.equal(routeToHash(routes[3]), '#practice')
  assert.equal(routeToHash(routes[4]), '#problem=two-sum')

  for (const route of routes) {
    assert.deepEqual(parseRouteFromHash(routeToHash(route)), route)
  }
})

test('HomePage links to interview, keyless practice, and resume, with four tracks and a theme toggle', async () => {
  const HomePage = await loadHomePageComponent()
  const baseTheme = {
    primary: '#2563EB',
    accent: '#1E40AF',
    background: '#FFFFFF',
    surface: '#F9FAFB',
    text: '#111827',
    textSecondary: '#6B7280',
    border: '#E5E7EB'
  }

  for (const isDarkMode of [false, true]) {
    const html = renderToStaticMarkup(
      React.createElement(HomePage, {
        theme: baseTheme,
        isDarkMode,
        onToggleTheme: () => {}
      })
    )

    assert.match(html, /<main\b/)
    assert.match(html, /<h1\b/)
    assert.match(html, /<a [^>]*href="#interview"[^>]*><span[^>]*>Start an interview/)
    assert.match(html, /<a [^>]*href="#practice"[^>]*><span[^>]*>Browse practice problems/)
    assert.match(html, /<a [^>]*href="#resume-interview"[^>]*>Open an existing interview/)
    assert.match(html, /no key needed/i)
    assert.match(html, /Machine Learning Engineering/)
    assert.match(html, /Quant Development/)
    assert.match(html, /Quant Research/)
    assert.match(html, /Software Engineering/)
    assert.ok(html.includes(isDarkMode ? 'Switch to light mode' : 'Switch to dark mode'))
    assert.doesNotMatch(html, /Create Problem|AI Question Generator/)
  }
})

test('PracticeCatalog renders loading, failure with Retry, empty catalog, and no-match states distinctly', async () => {
  const { default: PracticeCatalog } = await loadComponent('../src/components/PracticeCatalog.jsx')
  const baseTheme = {
    primary: '#2563EB',
    accent: '#1E40AF',
    background: '#FFFFFF',
    surface: '#F9FAFB',
    text: '#111827',
    textSecondary: '#6B7280',
    border: '#E5E7EB',
    error: '#EF4444'
  }

  const loadingHtml = renderToStaticMarkup(
    React.createElement(PracticeCatalog, {
      theme: baseTheme,
      problems: [],
      status: 'loading',
      errorMessage: null,
      searchQuery: '',
      sortOrder: 'title-asc',
      onSearchChange: () => {},
      onSortChange: () => {},
      onRetry: () => {}
    })
  )
  assert.match(loadingHtml, /Loading practice problems/i)
  assert.doesNotMatch(loadingHtml, /No practice problems available/i)
  assert.doesNotMatch(loadingHtml, /Retry/)

  const errorHtml = renderToStaticMarkup(
    React.createElement(PracticeCatalog, {
      theme: baseTheme,
      problems: [],
      status: 'error',
      errorMessage: 'Request timed out',
      searchQuery: '',
      sortOrder: 'title-asc',
      onSearchChange: () => {},
      onSortChange: () => {},
      onRetry: () => {}
    })
  )
  assert.match(errorHtml, /Request timed out/)
  assert.match(errorHtml, /<button[^>]*>Retry<\/button>/)
  assert.doesNotMatch(errorHtml, /No practice problems available/i)

  const emptyHtml = renderToStaticMarkup(
    React.createElement(PracticeCatalog, {
      theme: baseTheme,
      problems: [
        { ID: 'draft-only', Title: 'Draft Only', Type: 'draft', Languages: ['python'] }
      ],
      status: 'ready',
      errorMessage: null,
      searchQuery: '',
      sortOrder: 'title-asc',
      onSearchChange: () => {},
      onSortChange: () => {},
      onRetry: () => {}
    })
  )
  assert.match(emptyHtml, /No practice problems available/i)
  assert.doesNotMatch(emptyHtml, /Draft Only/)

  const noMatchHtml = renderToStaticMarkup(
    React.createElement(PracticeCatalog, {
      theme: baseTheme,
      problems: [
        { ID: 'two-sum', Title: 'Two Sum', Languages: ['python'] }
      ],
      status: 'ready',
      errorMessage: null,
      searchQuery: 'graph',
      sortOrder: 'title-asc',
      onSearchChange: () => {},
      onSortChange: () => {},
      onRetry: () => {}
    })
  )
  assert.match(noMatchHtml, /No problems found matching/i)
  assert.match(noMatchHtml, /Clear search/i)
  assert.doesNotMatch(noMatchHtml, /No practice problems available/i)
})

test('PracticeCatalog renders accessible links, coding/design labels, title sort, draft exclusion, and no learner delete controls', async () => {
  const { default: PracticeCatalog, filterAndSortCatalogProblems } = await loadComponent('../src/components/PracticeCatalog.jsx')
  const baseTheme = {
    primary: '#2563EB',
    accent: '#1E40AF',
    background: '#FFFFFF',
    surface: '#F9FAFB',
    text: '#111827',
    textSecondary: '#6B7280',
    border: '#E5E7EB',
    error: '#EF4444'
  }

  const problems = [
    { ID: 'zeta-design', Title: 'Zeta Feature Store', Type: 'system_design', Languages: [] },
    { ID: 'alpha-code', Title: 'Alpha Sum', Languages: ['python', 'go'] },
    { ID: 'beta-code', Title: 'Beta Tree', Type: 'coding', Languages: ['python'] },
    { ID: 'secret-draft', Title: 'Secret Draft', Type: 'draft', Languages: ['python'] }
  ]

  const asc = filterAndSortCatalogProblems(problems, { searchQuery: '', sortOrder: 'title-asc' })
  assert.deepEqual(asc.map(p => p.ID), ['alpha-code', 'beta-code', 'zeta-design'])

  const desc = filterAndSortCatalogProblems(problems, { searchQuery: '', sortOrder: 'title-desc' })
  assert.deepEqual(desc.map(p => p.ID), ['zeta-design', 'beta-code', 'alpha-code'])

  const html = renderToStaticMarkup(
    React.createElement(PracticeCatalog, {
      theme: baseTheme,
      problems,
      status: 'ready',
      errorMessage: null,
      searchQuery: '',
      sortOrder: 'title-asc',
      onSearchChange: () => {},
      onSortChange: () => {},
      onRetry: () => {},
      showAuthoringControls: false,
      isAuthoringMode: false
    })
  )

  assert.match(html, /<label[^>]*for="practice-search"[^>]*>Search problems<\/label>/)
  assert.match(html, /<label[^>]*for="practice-sort"[^>]*>Sort by title<\/label>/)
  assert.doesNotMatch(html, /<option[^>]*value="type"/)
  assert.match(html, /3 of 3 problems/)
  assert.match(html, /<a [^>]*href="#problem=alpha-code"/)
  assert.match(html, /<a [^>]*href="#problem=beta-code"/)
  assert.match(html, /<a [^>]*href="#problem=zeta-design"/)
  assert.doesNotMatch(html, /Secret Draft/)
  assert.match(html, /Coding/)
  assert.match(html, /System Design/)
  assert.match(html, /Ungraded/i)
  assert.doesNotMatch(html, /Clear All|Clean AI|Delete problem/i)
})

test('practice type filter composes with search, sort, and draft visibility', async () => {
  const { default: PracticeCatalog, filterAndSortCatalogProblems } = await loadComponent('../src/components/PracticeCatalog.jsx')
  const problems = [
    { ID: 'feature-alpha', Title: 'Alpha Features', Type: 'system_design' },
    { ID: 'feature-beta', Title: 'Beta Features', type: 'system_design' },
    { ID: 'feature-code', Title: 'Feature Counter' },
    { ID: 'draft', Title: 'Feature Draft', Type: 'draft' }
  ]
  const ids = (options) => filterAndSortCatalogProblems(problems, options).map((problem) => problem.ID)
  assert.deepEqual(ids({ searchQuery: 'feature', problemType: 'system_design', sortOrder: 'title-desc' }), ['feature-beta', 'feature-alpha'])
  assert.deepEqual(ids({ problemType: 'coding' }), ['feature-code'])
  assert.ok(!ids({ problemType: 'all' }).includes('draft'))
  assert.ok(ids({ problemType: 'all', includeDrafts: true }).includes('draft'))

  const render = (props) => renderToStaticMarkup(React.createElement(PracticeCatalog, {
    theme: {}, problems, onProblemTypeChange: () => {}, ...props
  }))
  const design = render({ problemType: 'system_design' })
  assert.match(design, /<label[^>]*for="practice-type"[^>]*>Problem type/)
  assert.match(design, /<option value="system_design" selected="">System Design/)
  assert.match(design, /2 of 3 problems/)
  assert.doesNotMatch(design, /Feature Counter|Feature Draft/)
  const noMatch = render({ problemType: 'coding', searchQuery: 'Beta' })
  assert.match(noMatch, /No problems found matching/)
  assert.match(noMatch, /Reset filters/)
})

test('practice statements render readable plain text, Markdown structures, and safe literal markup', async () => {
  const { default: PracticeStatement } = await loadComponent('../src/components/PracticeStatement.jsx')
  const render = (statement) => renderToStaticMarkup(React.createElement(PracticeStatement, { statement }))
  const html = render('## Requirements\n\n* **Inputs:** Read `N`.\n* **Output:** Print the mean.\n\n1. Try one value\n2. Try two values\n\n```text\n  1 < 2\n\n  <script>not markup</script>\n```')
  assert.match(html, /<h3>Requirements<\/h3>/)
  assert.match(html, /<ul><li><strong>Inputs:<\/strong> Read <code>N<\/code>\.<\/li>/)
  assert.match(html, /<ol><li>Try one value<\/li><li>Try two values<\/li><\/ol>/)
  assert.match(html, /<pre><code>  1 &lt; 2\n\n  &lt;script&gt;not markup&lt;\/script&gt;<\/code><\/pre>/)
  assert.match(render('<img onerror="bad" />'), /&lt;img/)
  assert.match(render('Read N values.'), /<p>Read N values\.<\/p>/)
  assert.match(render(''), /No statement provided/)
})

test('PracticeProblemState renders not-found, error with Retry, and draft notice without redirecting', async () => {
  const {
    default: PracticeProblemState,
    canRunOrSubmitProblem
  } = await loadComponent('../src/components/PracticeProblemState.jsx')
  const baseTheme = {
    primary: '#2563EB',
    accent: '#1E40AF',
    background: '#FFFFFF',
    surface: '#F9FAFB',
    text: '#111827',
    textSecondary: '#6B7280',
    border: '#E5E7EB',
    error: '#EF4444',
    warning: '#F59E0B'
  }

  assert.equal(canRunOrSubmitProblem({ ID: 'a' }), true)
  assert.equal(canRunOrSubmitProblem({ ID: 'b', Type: 'coding' }), true)
  assert.equal(canRunOrSubmitProblem({ ID: 'c', Type: 'system_design' }), false)
  assert.equal(canRunOrSubmitProblem({ ID: 'd', Type: 'draft' }), false)

  const notFoundHtml = renderToStaticMarkup(
    React.createElement(PracticeProblemState, {
      theme: baseTheme,
      status: 'not-found',
      problemId: 'missing-id',
      onRetry: () => {}
    })
  )
  assert.match(notFoundHtml, /Problem not found/i)
  assert.match(notFoundHtml, /missing-id/)
  assert.match(notFoundHtml, /<a [^>]*href="#practice"/)

  const errorHtml = renderToStaticMarkup(
    React.createElement(PracticeProblemState, {
      theme: baseTheme,
      status: 'error',
      problemId: 'two-sum',
      errorMessage: 'Request timed out',
      onRetry: () => {}
    })
  )
  assert.match(errorHtml, /Request timed out/)
  assert.match(errorHtml, /<button[^>]*>Retry<\/button>/)
  assert.match(errorHtml, /<a [^>]*href="#practice"/)

  const draftHtml = renderToStaticMarkup(
    React.createElement(PracticeProblemState, {
      theme: baseTheme,
      status: 'draft-notice',
      problemId: 'ml-iris-classification'
    })
  )
  assert.match(draftHtml, /Draft problem/i)
  assert.match(draftHtml, /Running and submitting are disabled/i)
})
