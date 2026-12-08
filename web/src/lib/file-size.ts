/** Human-readable size for version file lists; missing/negative sizes are unknown. */
export function formatFileSize(size: number, unknown = '—'): string {
  if (!Number.isFinite(size) || size < 0) return unknown
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KiB`
  return `${(size / (1024 * 1024)).toFixed(1)} MiB`
}
