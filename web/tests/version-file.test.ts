import assert from 'node:assert/strict'
import test from 'node:test'
import { mapVersionView, mapWorkCard } from '../src/lib/api-mapping.ts'
import { canOpenImmersivePreview, embeddedFileText, isPublicPublished, mainDocumentPath, pickDocumentEntry, pickFileEntry } from '../src/lib/version-file.ts'

function version(overrides: Record<string, unknown> = {}) {
  return mapVersionView({
    id: 'ver_1', workId: 'wk_1', semver: 'v1.0.0', status: 'published', digest: 'sha256:x',
    preview: { kind: 'document', entryPath: null, url: null },
    files: [
      { path: 'SKILL.md', size: 10, sha256: 'sha256:a', contentType: 'text/markdown' },
      { path: 'references/checklist.md', size: 10, sha256: 'sha256:b', contentType: 'text/markdown' },
    ],
    ...overrides,
  })
}

test('document entry falls back from a null server entry to README/SKILL/prompt candidates', () => {
  assert.equal(pickDocumentEntry(version({ preview: { kind: 'document', entryPath: 'README.md', url: null } })), 'README.md')
  assert.equal(pickDocumentEntry(version()), 'SKILL.md', 'skill packages fall back to SKILL.md')
  const readme = version({ files: [{ path: 'docs/README.md', size: 1, sha256: 'sha256:a', contentType: 'text/markdown' }] })
  assert.equal(pickDocumentEntry(readme), 'docs/README.md')
  const prompt = version({ files: [{ path: 'prompt.md', size: 1, sha256: 'sha256:a', contentType: 'text/markdown' }] })
  assert.equal(pickDocumentEntry(prompt), 'prompt.md')
  assert.equal(pickDocumentEntry(version({ files: [] })), '', 'no candidate stays empty instead of inventing a path')
})

test('file entry prefers prompt files and otherwise the first markdown file', () => {
  assert.equal(pickFileEntry(version({ preview: { kind: 'file', entryPath: null, url: null } })), 'SKILL.md')
  assert.equal(pickFileEntry(version({ preview: { kind: 'file', entryPath: 'notes.txt', url: null } })), 'notes.txt')
  assert.equal(pickFileEntry(version({ preview: { kind: 'file', entryPath: null, url: null }, files: [{ path: 'a/b.md', size: 1, sha256: 'sha256:a', contentType: 'text/markdown' }] })), 'a/b.md')
})

test('public published versions are eligible for the registry file fallback', () => {
  const work = mapWorkCard({ id: 'wk_1', title: '周报速写', kind: 'skill', visibility: 'public', defaultVersionId: 'ver_1' })
  const published = version()
  assert.equal(isPublicPublished(work, published), true)
  assert.equal(isPublicPublished({ ...work, visibility: 'private' }, published), false)
  assert.equal(isPublicPublished(work, version({ status: 'ready' })), false)
})


test('an explicit collection main document is labelled even when another README exists', () => {
  const explicit = version({
    preview: { kind: 'collection', entryPath: 'docs/guide.md', url: null },
    files: [
      { path: 'README.md', size: 1, sha256: 'sha256:a', contentType: 'text/markdown' },
      { path: 'docs/guide.md', size: 1, sha256: 'sha256:b', contentType: 'text/markdown' },
    ],
  })
  assert.equal(mainDocumentPath(explicit), 'docs/guide.md', 'explicit server entry wins over README detection')
  const generated = version({ preview: { kind: 'collection', entryPath: null, url: null }, files: [{ path: 'README.md', size: 1, sha256: 'sha256:a', contentType: 'text/markdown' }] })
  assert.equal(mainDocumentPath(generated), 'README.md')
  assert.equal(mainDocumentPath(version({ preview: { kind: 'collection', entryPath: null, url: null }, files: [] })), '', 'no main document stays empty')
})

test('only a web preview with a concrete entry can open the ticket-backed immersive route', () => {
  assert.equal(canOpenImmersivePreview(version({ preview: { kind: 'web', entryPath: 'index.html', url: null } })), true)
  assert.equal(canOpenImmersivePreview(version({ preview: { kind: 'web', entryPath: null, url: null } })), false)
  assert.equal(canOpenImmersivePreview(version({ preview: { kind: 'collection', entryPath: null, url: null } })), false)
  assert.equal(canOpenImmersivePreview(version({ preview: { kind: 'document', entryPath: 'README.md', url: null } })), false, 'non-web previews stay in the inline directory/file view')
})


test('detail file text is used as a read-only fallback without a download request', async () => {
  const withText = version({ files: [{ path: 'docs/guide.md', size: 10, sha256: 'sha256:a', contentType: 'text/markdown', text: '# Embedded guide' }] })
  assert.equal(embeddedFileText(withText, 'docs/guide.md'), '# Embedded guide')
  assert.equal(embeddedFileText(withText, 'docs/missing.md'), undefined)
})
