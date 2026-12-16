// Only count the static import graph of the emitted entry, including any
// shared runtime. Dynamic chunks must not be requested until they are needed.
type File = { type: 'chunk'; fileName: string; isEntry: boolean; code: string; imports: string[] } | { type: 'asset' }

export function checkEntryBudget(bundle: Record<string, File>) {
  const seen = new Set<string>()
  let bytes = 0
  function include(name: string) {
    const file = bundle[name]
    if (!file || file.type !== 'chunk' || seen.has(name)) return
    seen.add(name)
    bytes += Buffer.byteLength(file.code)
    file.imports.forEach(include)
  }
  for (const file of Object.values(bundle)) {
    if (file.type === 'chunk' && file.isEntry) include(file.fileName)
  }
  if (!bytes || bytes > 760_000 || seen.size > 6) {
    throw new Error(`Gallery entry: ${bytes} bytes in ${seen.size} scripts (limit 760000 bytes, 6 scripts)`)
  }
  return { bytes, count: seen.size }
}
