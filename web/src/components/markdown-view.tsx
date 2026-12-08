import { Fragment, type ReactNode } from 'react'
import { CodeBlock } from '@/components/code-block'

type Block =
  | { kind: 'heading'; level: number; text: string }
  | { kind: 'paragraph'; text: string }
  | { kind: 'code'; text: string; language?: string }
  | { kind: 'ul'; items: string[] }
  | { kind: 'ol'; items: string[] }
  | { kind: 'quote'; text: string }
  | { kind: 'hr' }

/**
 * Small, dependency-free viewer for published Markdown. It intentionally
 * renders text nodes only (no raw HTML) so an uploaded README cannot inject
 * markup into the app. Code fences are read-only; highlighting is added by the
 * preview viewer later.
 */
export function MarkdownView({ text }: { text: string }) {
  const blocks = parseBlocks(text.replace(/\r\n?/g, '\n'))
  return <div className="grid min-w-0 gap-3 text-sm leading-relaxed wrap-anywhere">
    {blocks.map((block, index) => <Fragment key={index}>{renderBlock(block)}</Fragment>)}
  </div>
}

function renderBlock(block: Block): ReactNode {
  switch (block.kind) {
    case 'heading': {
      const className = block.level <= 2 ? 'text-lg font-semibold tracking-tight' : 'font-semibold'
      return block.level === 1
        ? <h2 className={className}>{inline(block.text)}</h2>
        : block.level === 2
          ? <h3 className={className}>{inline(block.text)}</h3>
          : <h4 className={className}>{inline(block.text)}</h4>
    }
    case 'paragraph': return <p className="whitespace-pre-line text-foreground/90">{inline(block.text)}</p>
    case 'code': return <CodeBlock code={block.text} language={block.language} />
    case 'ul': return <ul className="ml-5 grid list-disc gap-1">{block.items.map((item, index) => <li key={index}>{inline(item)}</li>)}</ul>
    case 'ol': return <ol className="ml-5 grid list-decimal gap-1">{block.items.map((item, index) => <li key={index}>{inline(item)}</li>)}</ol>
    case 'quote': return <blockquote className="border-l-2 border-border pl-3 text-muted-foreground">{inline(block.text)}</blockquote>
    case 'hr': return <hr className="border-border" />
  }
}

function parseBlocks(source: string): Block[] {
  const lines = source.split('\n')
  const blocks: Block[] = []
  let index = 0
  while (index < lines.length) {
    const line = lines[index]
    if (!line.trim()) { index += 1; continue }
    if (/^```/.test(line)) {
      const info = line.slice(3).trim().split(/\s+/)[0] ?? ''
      const code: string[] = []
      index += 1
      while (index < lines.length && !/^```/.test(lines[index])) { code.push(lines[index]); index += 1 }
      if (index < lines.length) index += 1
      blocks.push({ kind: 'code', text: code.join('\n'), ...(info ? { language: info } : {}) })
      continue
    }
    const heading = /^(#{1,4})\s+(.+)$/.exec(line)
    if (heading) {
      blocks.push({ kind: 'heading', level: heading[1].length, text: heading[2] })
      index += 1
      continue
    }
    if (/^\s*([-*_])\s*\1\s*\1[\s-*_]*$/.test(line)) { blocks.push({ kind: 'hr' }); index += 1; continue }
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = []
      while (index < lines.length && /^\s*[-*+]\s+/.test(lines[index])) {
        items.push(lines[index].replace(/^\s*[-*+]\s+/, ''))
        index += 1
      }
      blocks.push({ kind: 'ul', items })
      continue
    }
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = []
      while (index < lines.length && /^\s*\d+\.\s+/.test(lines[index])) {
        items.push(lines[index].replace(/^\s*\d+\.\s+/, ''))
        index += 1
      }
      blocks.push({ kind: 'ol', items })
      continue
    }
    if (/^\s*>\s?/.test(line)) {
      const quote: string[] = []
      while (index < lines.length && /^\s*>\s?/.test(lines[index])) {
        quote.push(lines[index].replace(/^\s*>\s?/, ''))
        index += 1
      }
      blocks.push({ kind: 'quote', text: quote.join(' ') })
      continue
    }
    const paragraph: string[] = [line]
    index += 1
    while (index < lines.length && lines[index].trim() && !isBlockStart(lines[index])) {
      paragraph.push(lines[index])
      index += 1
    }
    blocks.push({ kind: 'paragraph', text: paragraph.join('\n') })
  }
  return blocks
}

function isBlockStart(line: string): boolean {
  return /^```/.test(line) || /^#{1,4}\s+/.test(line) || /^\s*[-*+]\s+/.test(line) ||
    /^\s*\d+\.\s+/.test(line) || /^\s*>\s?/.test(line) || /^\s*([-*_])\s*\1\s*\1[\s-*_]*$/.test(line)
}

/** Inline emphasis/code/links; raw HTML stays text. */
function inline(text: string): ReactNode[] {
  const nodes: ReactNode[] = []
  const pattern = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\((https?:\/\/[^)\s]+)\))/g
  let last = 0
  let match: RegExpExecArray | null
  while ((match = pattern.exec(text))) {
    if (match.index > last) nodes.push(text.slice(last, match.index))
    const token = match[0]
    if (token.startsWith('**')) nodes.push(<strong key={nodes.length}>{token.slice(2, -2)}</strong>)
    else if (token.startsWith('`')) nodes.push(<code key={nodes.length} className="rounded bg-muted px-1 py-0.5 font-mono text-[0.92em]">{token.slice(1, -1)}</code>)
    else {
      const label = token.slice(1, token.indexOf(']'))
      const url = match[2]
      nodes.push(<a key={nodes.length} href={url} target="_blank" rel="nofollow noopener noreferrer" className="text-primary underline underline-offset-2">{label}</a>)
    }
    last = match.index + token.length
  }
  if (last < text.length) nodes.push(text.slice(last))
  return nodes
}
