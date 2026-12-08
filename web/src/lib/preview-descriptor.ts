import type { VersionView, WorkCard } from './api-types'
import { isCodeFilePath, isMarkdownFilePath } from './code-highlight'
import { canOpenImmersivePreview, officeEntryPath, pickDocumentEntry, pickFileEntry } from './version-file'

export type PreviewKind = 'web' | 'pdf' | 'markdown' | 'code' | 'document' | 'file' | 'unsupported'
export type PreviewDescriptor = { kind: PreviewKind; path: string }

/** The single place that turns a work/version/selected file into a viewer kind. */
export function describePreview(work: WorkCard, version: VersionView, selectedPath = ''): PreviewDescriptor {
  if (version.preview?.kind === 'web') {
    return canOpenImmersivePreview(version) ? { kind: 'web', path: pickDocumentEntry(version) ?? '' } : { kind: 'unsupported', path: '' }
  }
  // Match the server's ticket decision: only an explicit PDF entry is PDF.
  // A secondary .pdf file in a mixed bundle must not hijack a Markdown/entry
  // preview, because the server ticket still points at PreviewEntry.
  const entry = version.preview?.entryPath ?? ''
  if (/\.pdf$/i.test(entry)) return { kind: 'pdf', path: entry }
  const office = officeEntryPath(version)
  if (office) return { kind: 'pdf', path: office }
  const path = selectedPath || (work.kind === 'prompt' ? pickFileEntry(version) : pickDocumentEntry(version))
  if (!path) return { kind: 'unsupported', path: '' }
  if (isMarkdownFilePath(path)) return { kind: 'markdown', path }
  if (isCodeFilePath(path)) return { kind: 'code', path }
  if (version.preview?.kind === 'document' || version.preview?.kind === 'collection' || work.kind === 'prompt') return { kind: 'document', path }
  return { kind: 'file', path }
}
