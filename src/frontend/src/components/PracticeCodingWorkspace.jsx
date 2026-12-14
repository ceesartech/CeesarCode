import React, { useRef } from 'react'
import {
  getPracticePublicSample,
  resolveEffectiveProgramInput
} from '../practiceExecution'
import './PracticeCodingWorkspace.css'

const SUPPORTED_LANGUAGES = [
  { value: 'python', label: 'Python' },
  { value: 'cpp', label: 'C++' },
  { value: 'c', label: 'C' },
  { value: 'java', label: 'Java' },
  { value: 'javascript', label: 'JavaScript' },
  { value: 'typescript', label: 'TypeScript' },
  { value: 'swift', label: 'Swift' },
  { value: 'kotlin', label: 'Kotlin' },
  { value: 'scala', label: 'Scala' },
  { value: 'go', label: 'Go' },
  { value: 'ruby', label: 'Ruby' },
  { value: 'rust', label: 'Rust' },
  { value: 'sql', label: 'SQL' },
  { value: 'bash', label: 'Bash' }
]

function getMonacoLanguageId(language) {
  const languageMap = {
    python: 'python',
    javascript: 'javascript',
    typescript: 'typescript',
    java: 'java',
    cpp: 'cpp',
    c: 'c',
    go: 'go',
    rust: 'rust',
    ruby: 'ruby',
    swift: 'swift',
    kotlin: 'kotlin',
    scala: 'scala',
    sql: 'sql',
    bash: 'shell'
  }
  return languageMap[language] || 'plaintext'
}

export default function PracticeCodingWorkspace({
  problemId,
  partNumber = 0,
  isMultiPart = false,
  partsCount = 0,
  submittedParts = {},
  canRunOrSubmit = true,
  selectedLanguage = 'python',
  onLanguageChange,
  code = '',
  onCodeChange,
  onClearCode,
  inputState,
  onInputModeChange,
  onCustomInputChange,
  runState,
  submitState,
  isRunning = false,
  isSubmitting = false,
  onRun,
  onSubmit,
  onClearRun,
  onClearSubmit,
  theme,
  isDarkMode = false,
  EditorComponent,
  renderEditor
}) {
  const sample = getPracticePublicSample(problemId, partNumber)
  const effectiveMode = inputState?.mode === 'sample' && sample ? 'sample' : 'custom'
  const customInput = typeof inputState?.customInput === 'string' ? inputState.customInput : ''
  const effectiveInput = resolveEffectiveProgramInput(inputState, problemId, partNumber)

  const monacoActionsRef = useRef({})
  monacoActionsRef.current = {
    canRunOrSubmit,
    hasCode: Boolean(code && code.trim()),
    isRunning,
    isSubmitting,
    onRun,
    onSubmit,
    onClearCode
  }

  const actionDisabled = isRunning || isSubmitting || !canRunOrSubmit || !code.trim()
  const totalParts = partsCount + 1
  const isLastPart = partNumber >= totalParts - 1
  const isPartSubmitted = Boolean(submittedParts?.[partNumber])

  const submitLabel = (() => {
    if (isSubmitting) return 'Submitting...'
    if (isMultiPart && partsCount > 0) {
      if (isPartSubmitted) return `✓ Part ${partNumber + 1} Submitted`
      if (isLastPart) return '✓ Submit Final Part'
      return `Submit Part ${partNumber + 1} & Continue`
    }
    return '✓ Submit'
  })()

  const hasRunContent = Boolean(
    runState &&
    (runState.status === 'running' ||
      runState.status === 'done' ||
      runState.status === 'error' ||
      runState.stdout ||
      runState.stderr ||
      runState.error)
  )

  const hasSubmitContent = Boolean(
    submitState &&
    (submitState.status === 'submitting' ||
      submitState.status === 'done' ||
      submitState.status === 'error' ||
      submitState.verdict ||
      submitState.error)
  )

  const verdictTests = Array.isArray(submitState?.details?.tests) ? submitState.details.tests : []
  const passedTests = verdictTests.filter((test) => test?.status === 'AC').length
  const actionStatus = isRunning ? 'Running code.'
    : isSubmitting ? 'Grading submission.'
      : submitState?.status === 'done' ? `Submission: ${submitState.verdict}.`
        : runState?.status === 'done' ? 'Run finished. Output is available.' : ''

  const editorNode = renderEditor ? (
    renderEditor({
      language: getMonacoLanguageId(selectedLanguage),
      value: code,
      onChange: onCodeChange,
      theme: isDarkMode ? 'vs-dark' : 'light'
    })
  ) : EditorComponent ? (
    <EditorComponent
      height="100%"
      language={getMonacoLanguageId(selectedLanguage)}
      value={code}
      onChange={(value) => onCodeChange && onCodeChange(value || '')}
      theme={isDarkMode ? 'vs-dark' : 'light'}
      options={{
        minimap: { enabled: false },
        fontSize: 14,
        lineNumbers: 'on',
        scrollBeyondLastLine: false,
        automaticLayout: true,
        tabSize: 2,
        wordWrap: 'on',
        wrappingIndent: 'indent',
        fontFamily: '"SF Mono", Monaco, "Cascadia Code", "Roboto Mono", Consolas, "Liberation Mono", "Courier New", monospace',
        lineHeight: 24,
        padding: { top: 16, bottom: 16 },
        scrollbar: {
          vertical: 'auto',
          horizontal: 'auto',
          useShadows: false,
          verticalHasArrows: false,
          horizontalHasArrows: false
        },
        readOnly: false,
        cursorBlinking: 'blink',
        cursorSmoothCaretAnimation: 'on',
        smoothScrolling: true,
        renderWhitespace: 'selection',
        renderLineHighlight: 'all',
        selectOnLineNumbers: true,
        roundedSelection: false,
        contextmenu: true,
        mouseWheelZoom: false,
        quickSuggestions: true,
        suggestOnTriggerCharacters: true,
        acceptSuggestionOnEnter: 'on',
        tabCompletion: 'on',
        wordBasedSuggestions: 'matchingDocuments',
        formatOnPaste: false,
        formatOnType: false
      }}
      onMount={(editor, monaco) => {
        editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, () => {
          const current = monacoActionsRef.current
          if (current.canRunOrSubmit && current.hasCode && !current.isRunning && !current.isSubmitting) {
            current.onRun && current.onRun()
          }
        })

        editor.addCommand(monaco.KeyCode.F5, () => {
          const current = monacoActionsRef.current
          if (current.canRunOrSubmit && current.hasCode && !current.isRunning && !current.isSubmitting) {
            current.onRun && current.onRun()
          }
        })

        editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.Enter, () => {
          const current = monacoActionsRef.current
          if (current.canRunOrSubmit && current.hasCode && !current.isRunning && !current.isSubmitting) {
            current.onSubmit && current.onSubmit()
          }
        })

        editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyL, () => {
          const current = monacoActionsRef.current
          if (current.onClearCode) {
            current.onClearCode()
          }
        })
      }}
    />
  ) : null

  return (
    <div
      className="cq-practice-work-pane cq-practice-coding-pane"
      style={{ backgroundColor: theme.background }}
    >
      <div
        className="cq-practice-editor-toolbar"
        style={{
          padding: '8px 16px',
          borderBottom: `1px solid ${theme.border}`,
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          flexShrink: 0,
          gap: '8px',
          flexWrap: 'wrap'
        }}
      >
        <h4
          style={{
            margin: 0,
            color: theme.text,
            fontSize: '13px',
            fontWeight: '600'
          }}
        >
          Code Editor
        </h4>
        <div style={{ display: 'flex', gap: '6px', alignItems: 'center', flexWrap: 'wrap' }}>
          <select
            aria-label="Programming language"
            value={selectedLanguage}
            onChange={(e) => onLanguageChange && onLanguageChange(e.target.value)}
            style={{
              padding: '4px 8px',
              border: `1px solid ${theme.border}`,
              borderRadius: '4px',
              backgroundColor: theme.background,
              color: theme.text,
              fontSize: '12px',
              fontWeight: '500',
              cursor: 'pointer',
              minWidth: '100px',
              fontFamily: 'inherit'
            }}
          >
            {SUPPORTED_LANGUAGES.map((lang) => (
              <option key={lang.value} value={lang.value}>
                {lang.label}
              </option>
            ))}
          </select>
          <button
            type="button"
            onClick={() => onRun && onRun()}
            disabled={actionDisabled}
            style={{
              backgroundColor: actionDisabled ? theme.secondary : theme.primary,
              color: '#FFFFFF',
              border: 'none',
              borderRadius: '4px',
              padding: '5px 12px',
              fontSize: '12px',
              cursor: actionDisabled ? 'not-allowed' : 'pointer',
              fontWeight: '600'
            }}
          >
            {isRunning ? 'Running...' : 'Run'}
          </button>
          <button
            type="button"
            onClick={() => onSubmit && onSubmit()}
            disabled={actionDisabled}
            style={{
              backgroundColor: actionDisabled ? theme.secondary : theme.success,
              color: '#FFFFFF',
              border: 'none',
              borderRadius: '4px',
              padding: '5px 12px',
              fontSize: '12px',
              cursor: actionDisabled ? 'not-allowed' : 'pointer',
              fontWeight: '600'
            }}
          >
            {submitLabel}
          </button>
        </div>
      </div>

      <div
        data-editor-container
        className="cq-practice-editor-area"
        style={{ backgroundColor: theme.codeBackground }}
      >
        {editorNode}
      </div>

      <div
        className="cq-practice-io-deck"
        style={{
          borderTop: `1px solid ${theme.border}`,
          backgroundColor: theme.surface
        }}
      >
        <section
          aria-label="Program input"
          className="cq-practice-input-card"
          style={{
            border: `1px solid ${theme.border}`,
            backgroundColor: theme.background
          }}
        >
          <div className="cq-practice-card-header">
            <label
              htmlFor="cq-practice-program-input"
              style={{
                fontSize: '12px',
                fontWeight: '600',
                color: theme.text
              }}
            >
              Program input (stdin)
            </label>
            {sample && (
              <div className="cq-practice-mode-group" role="group" aria-label="Program input mode">
                <button
                  type="button"
                  aria-pressed={effectiveMode === 'sample'}
                  onClick={() => onInputModeChange && onInputModeChange('sample')}
                  style={{
                    padding: '3px 10px',
                    fontSize: '11px',
                    fontWeight: '600',
                    borderRadius: '4px',
                    cursor: 'pointer',
                    border: `1px solid ${effectiveMode === 'sample' ? theme.primary : theme.border}`,
                    backgroundColor: effectiveMode === 'sample' ? theme.primary : theme.surface,
                    color: effectiveMode === 'sample' ? '#FFFFFF' : theme.text
                  }}
                >
                  Sample
                </button>
                <button
                  type="button"
                  aria-pressed={effectiveMode === 'custom'}
                  onClick={() => onInputModeChange && onInputModeChange('custom')}
                  style={{
                    padding: '3px 10px',
                    fontSize: '11px',
                    fontWeight: '600',
                    borderRadius: '4px',
                    cursor: 'pointer',
                    border: `1px solid ${effectiveMode === 'custom' ? theme.primary : theme.border}`,
                    backgroundColor: effectiveMode === 'custom' ? theme.primary : theme.surface,
                    color: effectiveMode === 'custom' ? '#FFFFFF' : theme.text
                  }}
                >
                  Custom
                </button>
              </div>
            )}
          </div>

          {effectiveMode === 'sample' && sample ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
              <textarea
                id="cq-practice-program-input"
                className="cq-practice-stdin-textarea"
                value={effectiveInput}
                readOnly
                aria-readonly="true"
                rows={3}
                style={{
                  border: `1px solid ${theme.border}`,
                  backgroundColor: theme.surface,
                  color: theme.text
                }}
              />
              <div style={{ fontSize: '11px', color: theme.textSecondary }}>
                Expected output: <code>{sample.expectedStdout}</code>. Switch to Custom to edit stdin (your custom text is preserved).
              </div>
            </div>
          ) : (
            <textarea
              id="cq-practice-program-input"
              className="cq-practice-stdin-textarea"
              value={customInput}
              onChange={(e) => onCustomInputChange && onCustomInputChange(e.target.value)}
              placeholder="Optional stdin for Run (exact whitespace preserved; empty allowed)"
              rows={3}
              style={{
                border: `1px solid ${theme.border}`,
                backgroundColor: theme.codeBackground,
                color: theme.text
              }}
            />
          )}

          <div style={{ fontSize: '11px', color: theme.textSecondary }}>
            Run executes with Program input (not graded). Submit grades against tests independent of Program input.
          </div>
        </section>

        <div className="cq-practice-action-status" role="status">{actionStatus}</div>
        <div className="cq-practice-results-grid">
            {!hasRunContent && !hasSubmitContent && (
              <p className="cq-practice-result-card" style={{ margin: 0, color: theme.textSecondary, border: `1px solid ${theme.border}` }}>
                Run output and submission results appear here.
              </p>
            )}
            {hasRunContent && (
              <section
                aria-label="Run output"
                className="cq-practice-result-card"
                style={{
                  border: `1px solid ${runState.error ? theme.error : theme.border}`,
                  backgroundColor: theme.background
                }}
              >
                <div className="cq-practice-card-header">
                  <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                    <span style={{ fontSize: '12px', fontWeight: '600', color: theme.text }}>
                      Run output (not graded)
                    </span>
                    {runState.status === 'running' && (
                      <span className="cq-practice-badge" style={{ backgroundColor: theme.primary, color: '#FFFFFF' }}>
                        Running
                      </span>
                    )}
                    {runState.stale && (
                      <span className="cq-practice-badge" style={{ backgroundColor: theme.warning, color: '#111827' }}>
                        Stale
                      </span>
                    )}
                  </div>
                  {runState.status !== 'running' && (
                    <button
                      type="button"
                      onClick={() => onClearRun && onClearRun()}
                      style={{
                        backgroundColor: 'transparent',
                        border: `1px solid ${theme.border}`,
                        borderRadius: '4px',
                        padding: '2px 8px',
                        fontSize: '11px',
                        color: theme.textSecondary,
                        cursor: 'pointer'
                      }}
                    >
                      Clear
                    </button>
                  )}
                </div>

                {runState.stale && (
                  <div style={{ fontSize: '11px', color: theme.warning }}>
                    Code, language, or input changed since this Run.
                  </div>
                )}

                {runState.error && (
                  <div
                    role="alert"
                    style={{
                      fontSize: '12px',
                      color: theme.error,
                      padding: '6px 8px',
                      borderRadius: '4px',
                      border: `1px solid ${theme.error}`,
                      backgroundColor: theme.surface
                    }}
                  >
                    {runState.error}
                  </div>
                )}

                {runState.status !== 'running' && !runState.error && (
                  <>
                    <div>
                      <div style={{ fontSize: '11px', fontWeight: '600', color: theme.textSecondary, marginBottom: '4px' }}>
                        Standard output (stdout)
                      </div>
                      <pre
                        className="cq-practice-pre"
                        style={{
                          border: `1px solid ${theme.border}`,
                          backgroundColor: theme.codeBackground,
                          color: runState.stdout ? theme.text : theme.textSecondary
                        }}
                      >
                        {runState.stdout !== '' ? runState.stdout : '(No output)'}
                      </pre>
                    </div>
                    {runState.stderr !== '' && (
                      <div>
                        <div style={{ fontSize: '11px', fontWeight: '600', color: theme.error, marginBottom: '4px' }}>
                          Standard error (stderr)
                        </div>
                        <pre
                          className="cq-practice-pre"
                          style={{
                            border: `1px solid ${theme.error}`,
                            backgroundColor: theme.codeBackground,
                            color: theme.error
                          }}
                        >
                          {runState.stderr}
                        </pre>
                      </div>
                    )}
                  </>
                )}
              </section>
            )}

            {hasSubmitContent && (
              <section
                aria-label="Submission result"
                className="cq-practice-result-card"
                style={{
                  border: `1px solid ${submitState.error ? theme.error : (submitState.verdict === 'Accepted' ? theme.success : theme.border)}`,
                  backgroundColor: theme.background
                }}
              >
                <div className="cq-practice-card-header">
                  <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                    <span style={{ fontSize: '12px', fontWeight: '600', color: theme.text }}>
                      Submission result
                    </span>
                    {submitState.status === 'submitting' && (
                      <span className="cq-practice-badge" style={{ backgroundColor: theme.primary, color: '#FFFFFF' }}>
                        Submitting
                      </span>
                    )}
                    {submitState.verdict && (
                      <span
                        className="cq-practice-badge"
                        style={{
                          backgroundColor: submitState.verdict === 'Accepted' ? theme.success : theme.error,
                          color: '#FFFFFF'
                        }}
                      >
                        {submitState.verdict}
                      </span>
                    )}
                    {submitState.stale && (
                      <span className="cq-practice-badge" style={{ backgroundColor: theme.warning, color: '#111827' }}>
                        Stale
                      </span>
                    )}
                  </div>
                  {submitState.status !== 'submitting' && (
                    <button
                      type="button"
                      onClick={() => onClearSubmit && onClearSubmit()}
                      style={{
                        backgroundColor: 'transparent',
                        border: `1px solid ${theme.border}`,
                        borderRadius: '4px',
                        padding: '2px 8px',
                        fontSize: '11px',
                        color: theme.textSecondary,
                        cursor: 'pointer'
                      }}
                    >
                      Clear
                    </button>
                  )}
                </div>

                {submitState.stale && (
                  <div style={{ fontSize: '11px', color: theme.warning }}>
                    Code or language changed since this submission.
                  </div>
                )}

                {submitState.error && (
                  <div
                    role="alert"
                    style={{
                      fontSize: '12px',
                      color: theme.error,
                      padding: '6px 8px',
                      borderRadius: '4px',
                      border: `1px solid ${theme.error}`,
                      backgroundColor: theme.surface
                    }}
                  >
                    {submitState.error}
                  </div>
                )}

                {submitState.details?.compile_log && (
                  <pre
                    className="cq-practice-pre"
                    style={{
                      border: `1px solid ${theme.error}`,
                      backgroundColor: theme.codeBackground,
                      color: theme.error
                    }}
                  >
                    {submitState.details.compile_log}
                  </pre>
                )}

                {!submitState.error && verdictTests.length > 0 && (
                  <div style={{ fontSize: '11px', color: theme.textSecondary }}>
                    Passed {passedTests} of {verdictTests.length} test cases.
                  </div>
                )}
              </section>
            )}
        </div>
      </div>
    </div>
  )
}
