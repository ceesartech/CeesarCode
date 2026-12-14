const headingPattern = /^ {0,3}#{1,6}\s+(.+)$/
const listItemPattern = /^ {0,3}([-*+] |\d+\. )(.+)$/
const fencePattern = /^ {0,3}```[^`]*$/
const closingFencePattern = /^ {0,3}```\s*$/

function inlineText(text) {
  // Statements are authored or generated text, never HTML or executable links.
  return Array.from(text.matchAll(/`([^`\n]+)`|\*\*([^*\n]+)\*\*|([^*`]+|[*`])/g), (match) => {
    const [literal, code, strong] = match
    if (code) return <code key={match.index}>{code}</code>
    if (strong) return <strong key={match.index}>{strong}</strong>
    return literal
  })
}

function isBlockStart(line) {
  return !line.trim() || fencePattern.test(line) || headingPattern.test(line) || listItemPattern.test(line)
}

export default function PracticeStatement({ statement }) {
  if (typeof statement !== 'string' || !statement.trim()) {
    return <p className="cq-practice-statement-empty">No statement provided.</p>
  }

  const lines = statement.replace(/\r\n?/g, '\n').split('\n')
  const blocks = []
  let index = 0
  while (index < lines.length) {
    const key = index
    const line = lines[index++]
    if (!line.trim()) continue

    if (fencePattern.test(line)) {
      const code = []
      while (index < lines.length && !closingFencePattern.test(lines[index])) code.push(lines[index++])
      if (index < lines.length) index++
      blocks.push(<pre key={key}><code>{code.join('\n')}</code></pre>)
      continue
    }

    const heading = line.match(headingPattern)
    if (heading) {
      blocks.push(<h3 key={key}>{inlineText(heading[1])}</h3>)
      continue
    }

    const firstItem = line.match(listItemPattern)
    if (firstItem) {
      const ordered = /^\d/.test(firstItem[1])
      const items = [firstItem[2]]
      while (index < lines.length) {
        const item = lines[index].match(listItemPattern)
        if (!item || /^\d/.test(item[1]) !== ordered) break
        items.push(item[2])
        index++
      }
      const List = ordered ? 'ol' : 'ul'
      const start = ordered ? Number.parseInt(firstItem[1], 10) : undefined
      blocks.push(<List key={key} start={start === 1 ? undefined : start}>{items.map((item, offset) => <li key={offset}>{inlineText(item)}</li>)}</List>)
      continue
    }

    const paragraph = [line]
    while (index < lines.length && !isBlockStart(lines[index])) paragraph.push(lines[index++])
    blocks.push(<p key={key}>{inlineText(paragraph.join('\n'))}</p>)
  }

  return <div className="cq-practice-statement-body">{blocks}</div>
}
