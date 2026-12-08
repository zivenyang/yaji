import { FileArchive, FileCode, FileText, Image as ImageIcon } from 'lucide-react'

/** Shared icon mapping for version file lists. */
export function FileKindIcon({ path }: { path: string }) {
  const lower = path.toLowerCase()
  if (/\.(png|jpe?g|gif|webp|svg|avif|ico)$/.test(lower)) return <ImageIcon className="size-3.5 text-muted-foreground" aria-hidden="true" />
  if (/\.(js|mjs|cjs|ts|tsx|jsx|py|go|rs|java|css|html?|json|ya?ml|sh|bash|sql)$/.test(lower)) return <FileCode className="size-3.5 text-muted-foreground" aria-hidden="true" />
  if (/\.(md|markdown|txt|pdf|docx?|xlsx?|pptx?|csv|toml|xml)$/.test(lower)) return <FileText className="size-3.5 text-muted-foreground" aria-hidden="true" />
  return <FileArchive className="size-3.5 text-muted-foreground" aria-hidden="true" />
}
