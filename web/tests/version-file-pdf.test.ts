import assert from 'node:assert/strict'
import test from 'node:test'
import { officeEntryPath, pdfEntryPath } from '../src/lib/version-file.ts'

const version = (entryPath: string | null, kind: 'web' | 'document' | 'file' | 'collection', files: string[]) => ({
  preview: { kind, entryPath, url: null },
  files: files.map(path => ({ path, size: 1, sha256: 'sha256:x', contentType: 'application/pdf' })),
}) as never

test('PDF entry is selected only outside web previews', () => {
  assert.equal(pdfEntryPath(version('report.pdf', 'document', ['report.pdf'])), 'report.pdf')
  assert.equal(pdfEntryPath(version(null, 'document', ['a.md', 'b.pdf'])), 'b.pdf')
  assert.equal(pdfEntryPath(version('index.html', 'web', ['index.html', 'other.pdf'])), '')
  assert.equal(pdfEntryPath(version(null, 'collection', ['a.md'])), '')
})

test('Office entry is selected only outside web previews', () => {
  assert.equal(officeEntryPath(version('report.docx', 'document', ['report.docx'])), 'report.docx')
  assert.equal(officeEntryPath(version(null, 'document', ['a.md', 'b.xlsx'])), 'b.xlsx')
  assert.equal(officeEntryPath(version('index.html', 'web', ['index.html', 'c.pptx'])), '')
  assert.equal(officeEntryPath(version(null, 'collection', ['a.md'])), '')
})
