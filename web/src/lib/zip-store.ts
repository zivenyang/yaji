// 浏览器端 Store（无压缩）ZIP 打包。
//
// 目标：把文件夹/多文件选择变成确定性 ZIP，再交给 /api/transfers/uploads 分片
// 上传；浏览器不直连对象存储。为保证同一批文件得到同一字节序列（断点续传指纹
// 与后端 dist 校验都需要），这里固定：
// - method=0（store，不压缩），CRC32 按实际字节；
// - DOS 时间 mtime=0、日期 1980-01-01；
// - UTF-8 文件名（general purpose bit 11）；
// - 文件权限 0644、目录权限 0755（external attrs，Unix 版本）；
// - 条目按规范化路径的 UTF-8 字节序排序，目录条目先于其内容。
//
// 路径安全：拒绝绝对路径、盘符、`..`、NUL 与符号链接；自动补齐父目录条目，
// 因此空目录只要显式传入目录条目就会保留。

const LOCAL_SIGNATURE = 0x04034b50
const CENTRAL_SIGNATURE = 0x02014b50
const EOCD_SIGNATURE = 0x06054b50
const VERSION_NEEDED = 20
const VERSION_MADE_BY = 0x0314 // Unix, ZIP 2.0（external attrs 用 Unix 权限）
const UTF8_FLAG = 0x0800
const STORE_METHOD = 0
const DOS_TIME = 0
const DOS_DATE = 0x0021
const FILE_MODE = (0o100644 << 16) >>> 0
const DIR_MODE = ((0o040755 << 16) | 0x10) >>> 0

export type ZipEntryKind = 'file' | 'dir' | 'symlink'

export type ZipEntryInput = {
  /** 相对路径；文件用 `a/b.txt`，目录用 `empty/` 或 kind:'dir'。 */
  path: string
  data?: Uint8Array | Blob
  kind?: ZipEntryKind
}

export class ZipPathError extends Error {
  readonly code: string

  constructor(code: string, message: string) {
    super(message)
    this.name = 'ZipPathError'
    this.code = code
  }
}

const crcTable = (() => {
  const table = new Uint32Array(256)
  for (let index = 0; index < 256; index += 1) {
    let value = index
    for (let bit = 0; bit < 8; bit += 1) value = value & 1 ? 0xedb88320 ^ (value >>> 1) : value >>> 1
    table[index] = value >>> 0
  }
  return table
})()

export function crc32(data: Uint8Array): number {
  let value = 0xffffffff
  for (const byte of data) value = crcTable[(value ^ byte) & 0xff] ^ (value >>> 8)
  return (value ^ 0xffffffff) >>> 0
}

/**
 * 规范化并校验 ZIP 内路径。返回不以 `/` 开头的路径；目录保留末尾 `/`。
 * 传入的目录条目必须是显式 kind='dir' 或末尾 `/`，否则按文件处理。
 */
export function normalizeZipPath(rawPath: string, kind: ZipEntryKind = 'file'): string {
  if (typeof rawPath !== 'string' || rawPath.length === 0) throw new ZipPathError('zip_path_empty', '作品包内文件路径不能为空。')
  if (rawPath.includes('\u0000')) throw new ZipPathError('zip_path_invalid', '作品包内文件路径包含非法字符。')
  const unified = rawPath.replace(/\\/g, '/')
  if (unified.startsWith('/')) throw new ZipPathError('zip_path_absolute', `作品包内路径不能是绝对路径：${rawPath}`)
  if (/^[A-Za-z]:\//.test(unified)) throw new ZipPathError('zip_path_absolute', `作品包内路径不能包含盘符：${rawPath}`)
  if (unified.startsWith('~/')) throw new ZipPathError('zip_path_absolute', `作品包内路径不能使用家目录写法：${rawPath}`)
  const isDirectory = kind === 'dir' || unified.endsWith('/')
  const segments = unified.split('/')
  const clean: string[] = []
  for (const segment of segments) {
    if (!segment || segment === '.') continue
    if (segment === '..') throw new ZipPathError('zip_path_traversal', `作品包内路径不能包含 ..：${rawPath}`)
    clean.push(segment)
  }
  if (!clean.length) throw new ZipPathError('zip_path_empty', '作品包内文件路径不能为空。')
  if (kind === 'symlink') throw new ZipPathError('zip_symlink', `作品包不能包含符号链接：${rawPath}`)
  return `${clean.join('/')}${isDirectory ? '/' : ''}`
}

type PreparedEntry = {
  path: string
  isDirectory: boolean
  data: Uint8Array
  crc: number
}

async function readData(data: Uint8Array | Blob | undefined): Promise<Uint8Array> {
  if (data === undefined) return new Uint8Array(0)
  if (data instanceof Uint8Array) return data
  if (typeof Blob !== 'undefined' && data instanceof Blob) return new Uint8Array(await data.arrayBuffer())
  throw new ZipPathError('zip_data_invalid', '作品包文件内容必须是 Blob 或 Uint8Array。')
}

function equalBytes(left: Uint8Array, right: Uint8Array): number {
  const length = Math.min(left.length, right.length)
  for (let index = 0; index < length; index += 1) {
    if (left[index] !== right[index]) return left[index] - right[index]
  }
  return left.length - right.length
}

function parentDirectories(path: string): string[] {
  const segments = path.replace(/\/$/, '').split('/')
  const parents: string[] = []
  for (let index = 1; index < segments.length; index += 1) parents.push(`${segments.slice(0, index).join('/')}/`)
  return parents
}

function writeUint16(view: DataView, offset: number, value: number): number {
  view.setUint16(offset, value, true)
  return offset + 2
}

function writeUint32(view: DataView, offset: number, value: number): number {
  view.setUint32(offset, value >>> 0, true)
  return offset + 4
}

/**
 * 生成 Store ZIP 字节。同一输入（同路径、同字节、同顺序无关）输出完全一致。
 * 空目录：传入 `{path:'dir/', kind:'dir'}` 或 `{path:'dir/'}` 即保留；
 * 文件的父目录会自动补齐。
 */
export async function buildStoreZip(entries: readonly ZipEntryInput[]): Promise<Uint8Array> {
  const prepared = new Map<string, PreparedEntry>()
  const encoder = new TextEncoder()

  for (const entry of entries) {
    const normalized = normalizeZipPath(entry.path, entry.kind ?? 'file')
    if (prepared.has(normalized)) throw new ZipPathError('zip_path_duplicate', `作品包内路径重复：${normalized}`)
    if (normalized.endsWith('/')) {
      prepared.set(normalized, { path: normalized, isDirectory: true, data: new Uint8Array(0), crc: 0 })
      continue
    }
    const data = await readData(entry.data)
    if (data.length > 0xffffffff) throw new ZipPathError('zip_file_too_large', `作品包内文件过大：${normalized}`)
    prepared.set(normalized, { path: normalized, isDirectory: false, data, crc: crc32(data) })
  }

  // 自动补齐父目录，保证解压器能创建空目录。
  for (const entry of [...prepared.values()]) {
    for (const directory of parentDirectories(entry.path)) {
      if (!prepared.has(directory)) prepared.set(directory, { path: directory, isDirectory: true, data: new Uint8Array(0), crc: 0 })
    }
  }

  if (prepared.size > 0xffff) throw new ZipPathError('zip_too_many_entries', '作品包文件数量超过 ZIP 上限。')
  const ordered = [...prepared.values()].sort((left, right) => equalBytes(encoder.encode(left.path), encoder.encode(right.path)))
  const localParts: Uint8Array[] = []
  const centralParts: Uint8Array[] = []
  let offset = 0

  for (const entry of ordered) {
    const name = encoder.encode(entry.path)
    const size = entry.data.length
    const local = new Uint8Array(30 + name.length + size)
    const localView = new DataView(local.buffer)
    let cursor = 0
    cursor = writeUint32(localView, cursor, LOCAL_SIGNATURE)
    cursor = writeUint16(localView, cursor, VERSION_NEEDED)
    cursor = writeUint16(localView, cursor, UTF8_FLAG)
    cursor = writeUint16(localView, cursor, STORE_METHOD)
    cursor = writeUint16(localView, cursor, DOS_TIME)
    cursor = writeUint16(localView, cursor, DOS_DATE)
    cursor = writeUint32(localView, cursor, entry.crc)
    cursor = writeUint32(localView, cursor, size)
    cursor = writeUint32(localView, cursor, size)
    cursor = writeUint16(localView, cursor, name.length)
    cursor = writeUint16(localView, cursor, 0)
    local.set(name, cursor)
    local.set(entry.data, cursor + name.length)
    localParts.push(local)

    const central = new Uint8Array(46 + name.length)
    const centralView = new DataView(central.buffer)
    let centralCursor = 0
    centralCursor = writeUint32(centralView, centralCursor, CENTRAL_SIGNATURE)
    centralCursor = writeUint16(centralView, centralCursor, VERSION_MADE_BY)
    centralCursor = writeUint16(centralView, centralCursor, VERSION_NEEDED)
    centralCursor = writeUint16(centralView, centralCursor, UTF8_FLAG)
    centralCursor = writeUint16(centralView, centralCursor, STORE_METHOD)
    centralCursor = writeUint16(centralView, centralCursor, DOS_TIME)
    centralCursor = writeUint16(centralView, centralCursor, DOS_DATE)
    centralCursor = writeUint32(centralView, centralCursor, entry.crc)
    centralCursor = writeUint32(centralView, centralCursor, size)
    centralCursor = writeUint32(centralView, centralCursor, size)
    centralCursor = writeUint16(centralView, centralCursor, name.length)
    centralCursor = writeUint16(centralView, centralCursor, 0)
    centralCursor = writeUint16(centralView, centralCursor, 0)
    centralCursor = writeUint16(centralView, centralCursor, 0)
    centralCursor = writeUint16(centralView, centralCursor, 0)
    centralCursor = writeUint32(centralView, centralCursor, entry.isDirectory ? DIR_MODE : FILE_MODE)
    centralCursor = writeUint32(centralView, centralCursor, offset)
    central.set(name, centralCursor)
    centralParts.push(central)

    offset += local.length
  }

  const centralOffset = offset
  const centralSize = centralParts.reduce((total, part) => total + part.length, 0)
  const end = new Uint8Array(22)
  const endView = new DataView(end.buffer)
  let endCursor = 0
  endCursor = writeUint32(endView, endCursor, EOCD_SIGNATURE)
  endCursor = writeUint16(endView, endCursor, 0)
  endCursor = writeUint16(endView, endCursor, 0)
  endCursor = writeUint16(endView, endCursor, ordered.length)
  endCursor = writeUint16(endView, endCursor, ordered.length)
  endCursor = writeUint32(endView, endCursor, centralSize)
  endCursor = writeUint32(endView, endCursor, centralOffset)
  endCursor = writeUint16(endView, endCursor, 0)
  void endCursor

  if (offset > 0xffffffff || centralSize > 0xffffffff) throw new ZipPathError('zip_too_large', '作品包超过 4 GiB，无法打包为 ZIP。')
  const total = offset + centralSize + end.length
  const zip = new Uint8Array(total)
  let writeAt = 0
  for (const part of [...localParts, ...centralParts, end]) {
    zip.set(part, writeAt)
    writeAt += part.length
  }
  return zip
}

const ZIP_BLOB_TYPE = 'application/zip'

/** 打包成可直接上传的 Blob；调用方负责计算 SHA-256 作为断点续传指纹。 */
export async function createStoreZip(entries: readonly ZipEntryInput[]): Promise<Blob> {
  const bytes = await buildStoreZip(entries)
  return new Blob([bytes.slice().buffer], { type: ZIP_BLOB_TYPE })
}

/**
 * 把浏览器 File/FileList 或 webkitdirectory 结果转成 ZIP 条目。
 * `webkitRelativePath` 存在时去掉最外层所选文件夹名，避免包内多一层目录；
 * 多选文件用文件名；重名会在 buildStoreZip 阶段报错而不是静默覆盖。
 */
export function filesToZipEntries(files: readonly File[], options: { stripRootFolder?: boolean } = {}): ZipEntryInput[] {
  const stripRoot = options.stripRootFolder ?? true
  const entries: ZipEntryInput[] = []
  for (const file of files) {
    const relative = file.webkitRelativePath || file.name
    let path = relative.replace(/\\/g, '/')
    if (stripRoot && path.includes('/')) path = path.slice(path.indexOf('/') + 1)
    entries.push({ path, data: file })
  }
  return entries
}
