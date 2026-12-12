// Monaco must come from the local bundle, not a CDN.
//
// @monaco-editor/react defaults to loading the editor from cdn.jsdelivr.net. That is a
// hard failure when the CDN is unreachable, and it is unacceptable in an interview: the
// editor would silently render blank. Importing monaco-editor directly and handing it to
// the loader removes the network dependency entirely.
import * as monaco from 'monaco-editor'
import { loader } from '@monaco-editor/react'

// Vite needs explicit worker constructors. Each is bundled as its own chunk.
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import JsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker'
import CssWorker from 'monaco-editor/esm/vs/language/css/css.worker?worker'
import HtmlWorker from 'monaco-editor/esm/vs/language/html/html.worker?worker'
import TsWorker from 'monaco-editor/esm/vs/language/typescript/ts.worker?worker'

self.MonacoEnvironment = {
  getWorker(_workerId, label) {
    switch (label) {
      case 'json':
        return new JsonWorker()
      case 'css':
      case 'scss':
      case 'less':
        return new CssWorker()
      case 'html':
      case 'handlebars':
      case 'razor':
        return new HtmlWorker()
      case 'typescript':
      case 'javascript':
        return new TsWorker()
      default:
        return new EditorWorker()
    }
  }
}

loader.config({ monaco })

export { monaco }
