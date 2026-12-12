// Fails when source code reads a name that is declared nowhere in scope.
//
// A reference to an undeclared variable compiles and bundles cleanly, then throws at runtime
// ("Can't find variable: poolForm"). Vite does not catch it, so this check does, using Babel's
// scope analysis from the dev dependencies already installed.
import { lstatSync, readFileSync, readdirSync } from 'node:fs'
import { join, relative } from 'node:path'
import { parse } from '@babel/parser'
import traverseModule from '@babel/traverse'

const traverse = traverseModule.default || traverseModule

// Browser globals the app uses. Node's own globals are accepted through globalThis below.
const BROWSER_GLOBALS = new Set([
  'window', 'document', 'navigator', 'location', 'history', 'localStorage', 'sessionStorage',
  'fetch', 'Headers', 'Request', 'Response', 'FormData', 'Blob', 'File', 'FileReader',
  'URL', 'URLSearchParams', 'WebSocket', 'Worker', 'self', 'alert', 'confirm', 'prompt',
  'requestAnimationFrame', 'cancelAnimationFrame', 'getComputedStyle', 'matchMedia',
  'ResizeObserver', 'MutationObserver', 'IntersectionObserver', 'HTMLElement', 'Element',
  'Node', 'Event', 'CustomEvent', 'KeyboardEvent', 'MouseEvent', 'DOMParser', 'Image',
  'SpeechRecognition', 'webkitSpeechRecognition', 'MediaRecorder', 'AudioContext',
  'speechSynthesis', 'SpeechSynthesisUtterance', 'crypto', 'performance', 'screen',
  'indexedDB', 'caches', 'BroadcastChannel', 'AbortController', 'TextEncoder', 'TextDecoder',
  'Intl', 'structuredClone', 'queueMicrotask', 'atob', 'btoa', 'XMLHttpRequest',
  'ClipboardItem', 'DataTransfer', 'Option', 'Audio', 'Notification', 'origin', 'top', 'parent',
  'innerWidth', 'innerHeight', 'devicePixelRatio', 'scrollTo', 'open', 'close', 'print'
])
// Injected at build time by Vite.
const BUILD_GLOBALS = new Set(['import', '__APP_VERSION__'])

function isKnownGlobal(name) {
  return BROWSER_GLOBALS.has(name) || BUILD_GLOBALS.has(name) || name in globalThis
}

function sourceFiles(dir) {
  const out = []
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry)
    const st = lstatSync(full)
    // Skip symbolic links so a link cannot pull in files outside src or create a directory loop.
    if (st.isSymbolicLink()) continue
    if (st.isDirectory()) {
      out.push(...sourceFiles(full))
    } else if (/\.(jsx?|mjs)$/.test(entry)) {
      out.push(full)
    }
  }
  return out
}

function check(file) {
  const code = readFileSync(file, 'utf8')
  const ast = parse(code, { sourceType: 'module', plugins: ['jsx'], errorRecovery: false })
  const problems = []
  traverse(ast, {
    ReferencedIdentifier(path) {
      const { name } = path.node
      // JSX tags in lower case are HTML elements, not variables.
      if (path.parentPath.isJSXOpeningElement() || path.parentPath.isJSXClosingElement()) {
        if (/^[a-z]/.test(name)) return
      }
      if (path.isJSXIdentifier() && !path.parentPath.isJSXOpeningElement() &&
          !path.parentPath.isJSXClosingElement() && !path.parentPath.isJSXMemberExpression()) {
        return
      }
      if (path.scope.hasBinding(name, true) || isKnownGlobal(name)) return
      const { line, column } = path.node.loc.start
      problems.push(`${file}:${line}:${column + 1}: '${name}' is not defined`)
    }
  })
  return problems
}

const root = process.argv[2] || 'src'
// Refuse a symlink root so the checker cannot be pointed outside the intended source tree.
if (lstatSync(root.replace(/\/+$/, '') || '/').isSymbolicLink()) {
  console.error(`Refusing symlink root: ${root}`)
  process.exit(1)
}
const problems = sourceFiles(root).flatMap(check)
if (problems.length > 0) {
  for (const p of problems) console.error(relative(process.cwd(), p))
  console.error(`\n${problems.length} undefined name(s). Declare them or fix the reference.`)
  process.exit(1)
}
console.log(`check-undefined: ${sourceFiles(root).length} files clean`)
