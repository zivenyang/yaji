import assert from 'node:assert/strict'
import test from 'node:test'
import {
  chapterTitle,
  experienceSearch,
  hasNativeViewer,
  inkColors,
  isTextFile,
  maxTableRows,
  orderedFiles,
  packageSummary,
  tableSample,
  usesNativePreview,
  workIntroduction,
} from '../src/lib/experience.ts'
import type { VersionFile } from '../src/lib/api-types.ts'
import { validateWorkSearch } from '../src/lib/domain.ts'

const file = (path: string, text?: string): VersionFile => ({
  path,
  size: 1,
  contentType: 'application/octet-stream',
  sha256: '',
  text,
})
const doc = {
  files: [
    file('data/set.csv'),
    file('chapters/one.md', '# Dawn\n\nA'),
    file('README.md'),
    file('SKILL.md'),
    file('notes.bin', '\0\x01'),
  ],
  preview: null,
}

test('file choice respects authored entries, kind, and document order', () => {
  assert.equal(orderedFiles('doc', doc)[0].path, 'README.md')
  assert.equal(orderedFiles('bundle', doc)[0].path, 'data/set.csv')
  assert.equal(orderedFiles('skill', doc)[0].path, 'SKILL.md')
  const files = orderedFiles('doc', {
    ...doc,
    preview: { kind: 'collection', entryPath: 'chapters/one.md', url: null },
  })
  assert.equal(chapterTitle(files[0]), 'Dawn')
  assert.equal(chapterTitle(files[1]), 'data/set.csv')
  assert.equal(files.length, new Set(files).size)
  assert.equal(isTextFile(doc.files[4]), false)
  assert.equal(isTextFile(doc.files[0]), true)
})

test('fixed links retain an example or file ordinal, never a path or stale selection', () => {
  const version = {
    id: 'ver_x',
    files: doc.files,
    showcase: {
      headline: 'Dawn',
      examples: [
        { before: 'a', after: 'b' },
        { before: 'c', after: 'd' },
      ],
    },
  }
  assert.deepEqual(experienceSearch(version, 'chapters/one.md', 2), { version: 'ver_x', part: 2 })
  assert.deepEqual(experienceSearch(version, '', 2), { version: 'ver_x', example: 2 })
  assert.deepEqual(experienceSearch(version, 'missing'), { version: 'ver_x' })
  assert.deepEqual(validateWorkSearch({ version: 'ver_x', part: 2 }), { version: 'ver_x', part: 2 })
  for (const part of [-1, 0, 1.5, Infinity, 'notes.bin', true])
    assert.equal(validateWorkSearch({ part, version: 'ver_x' }).part, undefined)
  assert.equal(validateWorkSearch({ part: 2 }).part, undefined)
  assert.equal(validateWorkSearch({ version: 'ver_x', part: 2, example: 1 }).part, undefined)
})

test('a selected file takes precedence over a native package entry preview', () => {
  const version = {
    id: 'ver_x',
    files: [file('index.html')],
    preview: { kind: 'web' as const, entryPath: 'index.html', url: null },
  }
  assert.equal(usesNativePreview(version, ''), true)
  assert.equal(usesNativePreview(version, 'notes.md'), false)
})

test('CSV sample handles BOM, quoted commas, escaped quotes, line breaks and blank cells', () => {
  assert.deepEqual(tableSample('\ufefftitle,content,notes\r\n"a,b","say ""hi""\r\nagain",\r\n'), {
    headers: ['title', 'content', 'notes'],
    rows: [['a,b', 'say "hi"\nagain', '']],
    truncated: false,
  })
  assert.deepEqual(tableSample('x\ty\n1\t2', '\t')?.rows, [['1', '2']])
  const large = tableSample('A,B\n' + '1,2\n'.repeat(8000))
  assert.equal(large?.rows.length, maxTableRows)
  assert.equal(large?.truncated, true)
  for (const invalid of [
    '',
    'one',
    'a,b\nc,d,e',
    'a,b\n"missing,b',
    'A,B\nx,' + 'c'.repeat(4097),
    'a,'.repeat(35) + 'a\nb,c',
  ])
    assert.equal(tableSample(invalid), null)
})

test('color extraction accepts only six-digit hex colors, with a bounded, stable order', () => {
  assert.deepEqual(inkColors('#abcdef #ABCDEF #010203 #abcdefzz #999999ee #12a #fc44cc-11'), ['#ABCDEF', '#010203'])
  assert.equal(inkColors(Array.from({ length: 20 }, (_, i) => `#AABB${i + 40}`).join(' ')).length, 8)
})

test('package summary projects no URLs or unrecognised fields and does not require JSON', () => {
  assert.deepEqual(
    packageSummary(
      file(
        'server.json',
        JSON.stringify({
          name: 'Archive',
          remotes: [
            { type: 'streamable-http', url: 'https://demo.invalid' },
            { type: 'streamable-http' },
            { type: 'bogus' },
          ],
          private: true,
        }),
      ),
    ),
    { name: 'Archive', protocols: ['streamable-http'] },
  )
  assert.equal(packageSummary(file('server.json', '{')), null)
  assert.equal(packageSummary(file('server.json', '{}')), null)
  assert.equal(packageSummary(undefined), null)
})

test('ticketed media keep their fixed-version entry rules', () => {
  assert.equal(hasNativeViewer({ ...doc, files: [file('readme.md'), file('attachment.pdf')] }), false)
  assert.equal(hasNativeViewer({ ...doc, preview: { kind: 'document', entryPath: 'book.pdf', url: null } }), true)
  assert.equal(hasNativeViewer({ ...doc, preview: { kind: 'web', entryPath: 'index.html', url: null } }), true)
  assert.equal(hasNativeViewer({ ...doc, files: [file('press.docx')] }), true)
})

test('the work page shows the purpose alongside the showcase, even without a method', () => {
  const work = { title: '自然展签', summary: '把几行采集笔记整理成博物馆的展签。' }
  const showcase = { headline: '让一片叶子也拥有自己的展签' }
  assert.deepEqual(workIntroduction(work, { showcase, capability: null }), {
    headline: showcase.headline,
    summary: work.summary,
  })
  assert.deepEqual(workIntroduction(work, { showcase: null, capability: null }), {
    headline: undefined,
    summary: work.summary,
  })
})

test('repeated titles or summaries give way to a distinct task, without exposing usage instructions', () => {
  const work = { title: '周报速写', summary: '  周报速写 ' }
  const capability = { task: '整理一周进展', input: '记录', output: '周报', usage: '具体步骤' }
  assert.deepEqual(workIntroduction(work, { showcase: { headline: work.title }, capability }), {
    headline: undefined,
    summary: capability.task,
  })
  assert.deepEqual(workIntroduction(work, { showcase: { headline: capability.task }, capability }), {
    headline: capability.task,
    summary: undefined,
  })
})
