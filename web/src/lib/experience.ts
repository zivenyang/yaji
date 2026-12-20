import type { VersionFile, VersionView, WorkCard, WorkKind } from './api-types.ts'
import { isCodeFilePath, isMarkdownFilePath } from './code-highlight.ts'
import { officeEntryPath } from './version-file.ts'

export type ExperienceProps = {
  work: WorkCard
  version: VersionView
  exampleIndex: number
  onExample: (index: number) => void
  selectedFile: string
  onFile: (path: string) => void
}

// A headline describes the result, while the summary explains the work.
// Fall back to the declared task when the author supplied no distinct summary.
export function workIntroduction(
  work: Pick<WorkCard, 'title' | 'summary'>,
  version: Pick<VersionView, 'showcase' | 'capability'>,
) {
  const title = work.title.trim()
  const headline = version.showcase?.headline.trim()
  const summary = [work.summary, version.capability?.task]
    .map((text) => text?.trim())
    .find((text) => text && text !== title && text !== headline)
  return { headline: headline && headline !== title ? headline : undefined, summary }
}

// Only an ordinal inside the pinned manifest is shareable. Never put a file
// path, a filter, clipboard contents or a temporary ticket into a link.
export function experienceSearch(
  version: Pick<VersionView, 'id' | 'files' | 'showcase'>,
  selected: string,
  exampleNumber?: number,
) {
  const part = selected ? version.files.findIndex((f) => f.path === selected) + 1 : 0
  if (part) return { version: version.id, part }
  if (exampleNumber && exampleNumber > 1 && version.showcase?.examples?.[exampleNumber - 1])
    return { version: version.id, example: exampleNumber }
  return { version: version.id }
}

export function hasNativeViewer(version: Pick<VersionView, 'preview' | 'files'>) {
  return (
    version.preview?.kind === 'web' || /\.pdf$/i.test(version.preview?.entryPath ?? '') || !!officeEntryPath(version)
  )
}

export function isTable(path: string) {
  return /\.(csv|tsv)$/i.test(path)
}

// Explicit file links should render the pinned file itself. A native viewer
// opens the package entry and cannot honor a selected file ordinal.
export function usesNativePreview(version: Pick<VersionView, 'preview' | 'files'>, selectedFile: string) {
  return !selectedFile && hasNativeViewer(version)
}
export function isTextFile(file: VersionFile) {
  return (
    isMarkdownFilePath(file.path) ||
    isCodeFilePath(file.path) ||
    isTable(file.path) ||
    /^text\//i.test(file.contentType) ||
    /\.(txt|json|yaml|yml|toml)$/i.test(file.path)
  )
}

// Explicit entries win. A useful starting file is still possible with only
// file metadata, without fetching every chapter or parsing an entire archive.
export function orderedFiles(kind: WorkKind | null, version: Pick<VersionView, 'files' | 'preview'>) {
  const files = version.files
  const entry =
    files.find((f) => f.path === version.preview?.entryPath) ??
    (kind === 'bundle' ? files.find((f) => isTable(f.path)) : undefined) ??
    (kind === 'skill' ? files.find((f) => /(^|\/)SKILL\.md$/i.test(f.path)) : undefined) ??
    (kind === 'prompt' ? files.find((f) => /(^|\/)prompt\.(txt|md)$/i.test(f.path)) : undefined) ??
    files.find((f) => /(^|\/)(index|readme)\.(md|txt|markdown)$/i.test(f.path)) ??
    files.find((f) => isMarkdownFilePath(f.path)) ??
    files.find(isTextFile)
  return entry ? [entry, ...files.filter((f) => f !== entry)] : files
}

export function chapterTitle(file: VersionFile) {
  return (isMarkdownFilePath(file.path) && file.text?.match(/^#\s+(.{1,90})$/m)?.[1]?.trim()) || file.path
}

export function inkColors(value: string) {
  return [...new Set((value.match(/#[0-9a-f]{6}(?![\w-])/gi) ?? []).map((token) => token.toUpperCase()))].slice(0, 8)
}

// Only display known manifest fields. Never turn a remote into a clickable
// link, install an extension or invoke a service in the gallery.
export function packageSummary(file?: VersionFile) {
  if (!file?.text || file.text.length > 100_000) return null
  try {
    const value = JSON.parse(file.text)
    if (!value || typeof value.name !== 'string' || !value.name.trim()) return null
    const protocols: string[] = []
    if (Array.isArray(value.remotes))
      for (const remote of value.remotes) {
        if (['streamable-http', 'sse'].includes(remote?.type) && !protocols.includes(remote.type))
          protocols.push(remote.type)
      }
    return { name: value.name.slice(0, 128) as string, protocols }
  } catch {
    return null
  }
}

export const maxTableRows = 100
// Bounded, read-only CSV/TSV sample. Quoted delimiters, escaped quotes, and
// multiline cells are data. Fall back to source for ambiguous input.
export function tableSample(text: string, delimiter: ',' | '\t' = ',') {
  if (!text || text.length > 1_048_576) return null
  const rows: string[][] = []
  let row: string[] = [],
    field = '',
    quoted = false,
    ended = false
  const input = text.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n')
  for (let index = 0; index <= input.length; index++) {
    const c = input[index] ?? '\n'
    if (quoted) {
      if (c !== '"') field += c
      else if (input[index + 1] === '"') {
        field += '"'
        index++
      } else {
        quoted = false
        ended = true
      }
      continue
    }
    if (c === delimiter || c === '\n') {
      if (c === '\n' && !row.length && !field && !ended) continue
      if (row.length >= 32 || field.length > 4096) return null
      row.push(field)
      field = ''
      ended = false
      if (c === '\n') {
        if (rows.length && row.length !== rows[0].length) return null
        rows.push(row)
        row = []
        if (rows.length > maxTableRows + 1) break
      }
    } else if (ended) return null
    else if (c === '"' && !field) quoted = true
    else field += c
  }
  if (quoted || rows.length < 2 || rows[0].length < 2) return null
  return { headers: rows[0], rows: rows.slice(1, maxTableRows + 1), truncated: rows.length > maxTableRows + 1 }
}
