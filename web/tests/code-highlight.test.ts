import assert from 'node:assert/strict'
import test from 'node:test'
import { highlightCode, isCodeFilePath, isMarkdownFilePath, languageForPath, normalizeCodeLanguage } from '../src/lib/code-highlight.ts'

const text = (tokens: ReturnType<typeof highlightCode>) => tokens.map(t => t.text).join('')
const kinds = (tokens: ReturnType<typeof highlightCode>) => tokens.map(t => t.kind)

test('JavaScript highlighting covers comments, strings, numbers and keywords', () => {
  const code = `// note\nconst n = 42;\nfunction greet(name) { return \`hi ${'${name}'}\` }`
  const tokens = highlightCode(code, 'js')
  assert.equal(text(tokens), code)
  assert.ok(kinds(tokens).includes('comment'))
  assert.ok(kinds(tokens).includes('string'))
  assert.ok(kinds(tokens).includes('number'))
  assert.ok(kinds(tokens).includes('keyword'))
  assert.ok(kinds(tokens).includes('function'))
})

test('Python and HTML are highlighted without losing bytes', () => {
  const py = `# note\ndef hello(name):\n    return "hi " + name\n`
  const pyTokens = highlightCode(py, 'python')
  assert.equal(text(pyTokens), py)
  assert.ok(kinds(pyTokens).includes('comment'))
  assert.ok(kinds(pyTokens).includes('string'))
  const html = `<main class="page">hello <strong>world</strong></main>`
  const htmlTokens = highlightCode(html, 'html')
  assert.equal(text(htmlTokens), html)
  assert.ok(kinds(htmlTokens).includes('tag'))
  assert.ok(kinds(htmlTokens).includes('attr'))
  assert.ok(kinds(htmlTokens).includes('string'))
})

test('unknown languages stay plain and all source is preserved', () => {
  assert.equal(normalizeCodeLanguage('made-up'), 'text')
  assert.equal(normalizeCodeLanguage('TSX'), 'typescript')
  const code = 'alpha < beta && gamma'
  const tokens = highlightCode(code, 'made-up')
  assert.equal(text(tokens), code)
  assert.deepEqual(new Set(kinds(tokens)), new Set(['plain']))
})

test('JSON booleans and strings highlight without HTML injection', () => {
  const code = `{"ok": true, "n": 1, "html": "<b>x</b>"}`
  const tokens = highlightCode(code, 'json')
  assert.equal(text(tokens), code)
  assert.ok(tokens.some(t => t.kind === 'string' && t.text.includes('<b>')))
  assert.ok(tokens.some(t => t.kind === 'keyword' && t.text === 'true'))
})

test('code file paths map to languages and ignore documents', () => {
  assert.equal(languageForPath('src/app.tsx'), 'typescript')
  assert.equal(languageForPath('scripts/run.sh'), 'bash')
  assert.equal(languageForPath('Dockerfile'), 'bash')
  assert.equal(languageForPath('README.md'), 'text')
  assert.equal(languageForPath('notes.txt'), 'text')
  assert.equal(isCodeFilePath('server/main.go'), true)
  assert.equal(isCodeFilePath('docs/guide.md'), false)
})

test('Markdown paths are distinct from code files', () => {
  assert.equal(isMarkdownFilePath('README.md'), true)
  assert.equal(isMarkdownFilePath('docs/guide.markdown'), true)
  assert.equal(isMarkdownFilePath('src/app.ts'), false)
})
