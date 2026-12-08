export type CodeTokenKind = 'plain' | 'comment' | 'string' | 'number' | 'keyword' | 'type' | 'function' | 'tag' | 'attr' | 'punctuation'
export type CodeToken = { text: string; kind: CodeTokenKind }

type LanguageConfig = {
  lineComment?: string[]
  blockComment?: [string, string]
  quotes?: string[]
  keywords?: Set<string>
  types?: Set<string>
  literals?: Set<string>
  html?: boolean
}

const jsKeywords = new Set('as async await break case catch class const continue debugger default delete do else export extends finally for from function get if import in instanceof let new of return set static super switch this throw try typeof var void while with yield interface type implements public private protected readonly enum declare abstract keyof infer is satisfies'.split(' '))
const jsTypes = new Set('string number boolean object symbol bigint any unknown never void Array Promise Record Map Set Date Error React'.split(' '))
const pythonKeywords = new Set('and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return True try while with yield match case'.split(' '))
const goKeywords = new Set('break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false'.split(' '))
const goTypes = new Set('string int int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 float32 float64 bool byte rune error any'.split(' '))
const rustKeywords = new Set('as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while'.split(' '))
const javaKeywords = new Set('abstract assert boolean break byte case catch char class const continue default do double else enum extends final finally float for goto if implements import instanceof int interface long native new package private protected public return short static strictfp super switch synchronized this throw throws transient try void volatile while true false null var record'.split(' '))
const bashKeywords = new Set('if then else elif fi for while until do done case esac function in select time coproc export local readonly declare typeset unset'.split(' '))
const sqlKeywords = new Set('select from where join left right inner outer full on group by order having insert into values update set delete create table alter drop index limit offset as and or not null is in like between case when then else end distinct union all exists'.split(' '))
const cssKeywords = new Set('@media @import @supports @keyframes @font-face @layer url var calc rgba rgb hsl hsla linear-gradient radial-gradient important'.split(' '))

const configs: Record<string, LanguageConfig> = {
  javascript: { lineComment: ['//'], blockComment: ['/*', '*/'], quotes: ["'", '"', '`'], keywords: jsKeywords, types: jsTypes, literals: new Set(['true', 'false', 'null', 'undefined', 'NaN', 'Infinity']) },
  typescript: { lineComment: ['//'], blockComment: ['/*', '*/'], quotes: ["'", '"', '`'], keywords: jsKeywords, types: jsTypes, literals: new Set(['true', 'false', 'null', 'undefined', 'NaN', 'Infinity']) },
  python: { lineComment: ['#'], quotes: ["'", '"'], keywords: pythonKeywords, types: new Set(['str', 'int', 'float', 'bool', 'list', 'dict', 'set', 'tuple', 'bytes']), literals: new Set(['True', 'False', 'None']) },
  go: { lineComment: ['//'], blockComment: ['/*', '*/'], quotes: ['"', '`'], keywords: goKeywords, types: goTypes },
  rust: { lineComment: ['//'], blockComment: ['/*', '*/'], quotes: ['"'], keywords: rustKeywords, types: new Set(['i8', 'i16', 'i32', 'i64', 'u8', 'u16', 'u32', 'u64', 'f32', 'f64', 'usize', 'isize', 'str', 'String', 'Vec', 'Option', 'Result', 'bool', 'char']) },
  java: { lineComment: ['//'], blockComment: ['/*', '*/'], quotes: ['"', "'"], keywords: javaKeywords, types: new Set(['String', 'Integer', 'Long', 'Double', 'Boolean', 'List', 'Map', 'Set', 'Object']) },
  sql: { lineComment: ['--'], blockComment: ['/*', '*/'], quotes: ["'", '"'], keywords: sqlKeywords },
  bash: { lineComment: ['#'], quotes: ['"', "'"], keywords: bashKeywords },
  css: { blockComment: ['/*', '*/'], quotes: ['"', "'"], keywords: cssKeywords },
  json: { quotes: ['"'], literals: new Set(['true', 'false', 'null']) },
  yaml: { lineComment: ['#'], quotes: ['"', "'"], literals: new Set(['true', 'false', 'null', 'yes', 'no', 'on', 'off']) },
  html: { html: true },
}

const aliases: Record<string, string> = {
  js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript', node: 'javascript',
  ts: 'typescript', tsx: 'typescript', py: 'python', python3: 'python', golang: 'go', rs: 'rust',
  sh: 'bash', shell: 'bash', zsh: 'bash', yml: 'yaml', htm: 'html', xml: 'html', svg: 'html', vue: 'html', svelte: 'html',
}
const plainAliases = new Set(['text', 'txt', 'plain', 'plaintext', 'markdown', 'md', ''])

export function normalizeCodeLanguage(value: string | null | undefined): string {
  const raw = (value ?? '').trim().toLowerCase().split(/\s+/)[0]
  if (!raw || plainAliases.has(raw)) return 'text'
  const normalized = aliases[raw] ?? raw
  return configs[normalized] ? normalized : 'text'
}

const extensionLanguage: Record<string, string> = {
  js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript',
  ts: 'typescript', tsx: 'typescript', py: 'python', pyw: 'python', go: 'go',
  rs: 'rust', java: 'java', sql: 'sql', sh: 'bash', bash: 'bash', zsh: 'bash',
  css: 'css', json: 'json', yaml: 'yaml', yml: 'yaml', html: 'html', htm: 'html',
  vue: 'html', svelte: 'html', xml: 'html', svg: 'html',
}

/** Pick a highlighter language from a version file path; non-code returns text. */
export function languageForPath(filePath: string): string {
  const base = (filePath.split('/').pop() ?? '').toLowerCase()
  if (base === 'dockerfile' || base === 'makefile' || base === '.env' || base.startsWith('.env.')) return 'bash'
  const ext = base.includes('.') ? base.slice(base.lastIndexOf('.') + 1) : ''
  return extensionLanguage[ext] ? normalizeCodeLanguage(extensionLanguage[ext]) : 'text'
}

/** Markdown documents get a preview/source switch in the floating viewer dock. */
export function isMarkdownFilePath(filePath: string): boolean {
  return /\.(md|markdown)$/i.test(filePath)
}

/** Code-file previews use the same highlighter as fenced Markdown blocks. */
export function isCodeFilePath(filePath: string): boolean {
  return languageForPath(filePath) !== 'text'
}

/** Tokenize source into highlighted spans; concatenating tokens always equals input. */
export function highlightCode(code: string, language?: string | null): CodeToken[] {
  const lang = normalizeCodeLanguage(language)
  if (lang === 'text') return code ? [{ text: code, kind: 'plain' }] : []
  if (lang === 'html') return highlightMarkup(code)
  const cfg = configs[lang] ?? {}
  return scanGeneric(code, cfg)
}

function scanGeneric(code: string, cfg: LanguageConfig): CodeToken[] {
  const tokens: CodeToken[] = []
  let i = 0
  const push = (text: string, kind: CodeTokenKind) => {
    if (!text) return
    const last = tokens[tokens.length - 1]
    if (last && last.kind === kind) last.text += text
    else tokens.push({ text, kind })
  }
  const lineComments = cfg.lineComment ?? []
  const blockComment = cfg.blockComment
  const quotes = cfg.quotes ?? ['"', "'"]
  while (i < code.length) {
    const rest = code.slice(i)
    const line = lineComments.find(prefix => rest.startsWith(prefix))
    if (line && (line !== '#' || i === 0 || /[\s;{(]/.test(code[i - 1]))) {
      const end = code.indexOf('\n', i)
      const stop = end < 0 ? code.length : end
      push(code.slice(i, stop), 'comment')
      i = stop
      continue
    }
    if (blockComment && rest.startsWith(blockComment[0])) {
      const end = code.indexOf(blockComment[1], i + blockComment[0].length)
      const stop = end < 0 ? code.length : end + blockComment[1].length
      push(code.slice(i, stop), 'comment')
      i = stop
      continue
    }
    const ch = code[i]
    if (quotes.includes(ch)) {
      const stop = scanString(code, i, ch)
      push(code.slice(i, stop), 'string')
      i = stop
      continue
    }
    if (/[0-9]/.test(ch) || (ch === '.' && /[0-9]/.test(code[i + 1] ?? ''))) {
      const match = /^(?:0x[0-9a-f]+|0b[01]+|\d+(?:\.\d+)?(?:e[+-]?\d+)?)/i.exec(rest)
      if (match) {
        push(match[0], 'number')
        i += match[0].length
        continue
      }
    }
    if (/[A-Za-z_$]/.test(ch)) {
      const match = /^[A-Za-z_$][\w$]*/.exec(rest)
      if (match) {
        const word = match[0]
        const after = code.slice(i + word.length).match(/^\s*\(/)
        const kind: CodeTokenKind = cfg.keywords?.has(word) ? 'keyword'
          : cfg.types?.has(word) ? 'type'
            : cfg.literals?.has(word) ? 'keyword'
              : after ? 'function' : 'plain'
        push(word, kind)
        i += word.length
        continue
      }
    }
    if (/[{}[\]().,;:+\-*/%=<>!?&|^~]/.test(ch)) {
      push(ch, 'punctuation')
      i += 1
      continue
    }
    push(ch, 'plain')
    i += 1
  }
  return tokens
}

function scanString(code: string, start: number, quote: string): number {
  let i = start + 1
  // Python triple-quoted strings.
  if ((quote === "'" || quote === '"') && code.slice(start, start + 3) === quote.repeat(3)) {
    const close = code.indexOf(quote.repeat(3), start + 3)
    return close < 0 ? code.length : close + 3
  }
  while (i < code.length) {
    if (code[i] === '\\') { i += 2; continue }
    if (code[i] === quote) return i + 1
    if (code[i] === '\n' && quote !== '`') return i
    i += 1
  }
  return code.length
}

function highlightMarkup(code: string): CodeToken[] {
  const tokens: CodeToken[] = []
  let i = 0
  const push = (text: string, kind: CodeTokenKind) => { if (text) tokens.push({ text, kind }) }
  while (i < code.length) {
    if (code.startsWith('<!--', i)) {
      const end = code.indexOf('-->', i + 4)
      const stop = end < 0 ? code.length : end + 3
      push(code.slice(i, stop), 'comment')
      i = stop
      continue
    }
    const ch = code[i]
    if (ch === '<') {
      const end = code.indexOf('>', i + 1)
      const stop = end < 0 ? code.length : end + 1
      const tag = code.slice(i, stop)
      const m = /^(<\/?)([A-Za-z][\w:-]*)([\s\S]*?)(\/?>)$/.exec(tag)
      if (m) {
        push(m[1], 'punctuation')
        push(m[2], 'tag')
        pushMarkupAttrs(m[3], tokens)
        push(m[4], 'punctuation')
      } else {
        push(tag, 'tag')
      }
      i = stop
      continue
    }
    const next = code.indexOf('<', i)
    const stop = next < 0 ? code.length : next
    push(code.slice(i, stop), 'plain')
    i = stop
  }
  return tokens
}

function pushMarkupAttrs(source: string, tokens: CodeToken[]) {
  let i = 0
  while (i < source.length) {
    const ch = source[i]
    if (/\s/.test(ch)) { tokens.push({ text: ch, kind: 'plain' }); i++; continue }
    if (ch === '=') { tokens.push({ text: ch, kind: 'punctuation' }); i++; continue }
    if (ch === '"' || ch === "'") {
      const end = scanString(source, i, ch)
      tokens.push({ text: source.slice(i, end), kind: 'string' })
      i = end
      continue
    }
    const m = /^[A-Za-z_:@][\w:.-]*/.exec(source.slice(i))
    if (m) { tokens.push({ text: m[0], kind: 'attr' }); i += m[0].length; continue }
    tokens.push({ text: ch, kind: 'punctuation' })
    i++
  }
}
