import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildStoreZip, createStoreZip, crc32, filesToZipEntries, normalizeZipPath, ZipPathError,
} from '../src/lib/zip-store.ts'

type ParsedEntry = {
  name: string
  flags: number
  method: number
  time: number
  date: number
  crc: number
  compressedSize: number
  size: number
  externalAttributes: number
  data: Uint8Array
}

/** 测试用最小中央目录解析器，不依赖第三方 ZIP 库。 */
function parseZip(bytes: Uint8Array): ParsedEntry[] {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const eocd = bytes.length - 22
  assert.equal(view.getUint32(eocd, true), 0x06054b50, 'end of central directory signature')
  assert.equal(view.getUint16(eocd + 20, true), 0, 'no archive comment')
  const count = view.getUint16(eocd + 10, true)
  let offset = view.getUint32(eocd + 16, true)
  const entries: ParsedEntry[] = []
  for (let index = 0; index < count; index += 1) {
    assert.equal(view.getUint32(offset, true), 0x02014b50, 'central directory signature')
    const flags = view.getUint16(offset + 8, true)
    const method = view.getUint16(offset + 10, true)
    const time = view.getUint16(offset + 12, true)
    const date = view.getUint16(offset + 14, true)
    const crc = view.getUint32(offset + 16, true)
    const compressedSize = view.getUint32(offset + 20, true)
    const size = view.getUint32(offset + 24, true)
    const nameLength = view.getUint16(offset + 28, true)
    const extraLength = view.getUint16(offset + 30, true)
    const commentLength = view.getUint16(offset + 32, true)
    const externalAttributes = view.getUint32(offset + 38, true)
    const localOffset = view.getUint32(offset + 42, true)
    const name = new TextDecoder().decode(bytes.subarray(offset + 46, offset + 46 + nameLength))
    assert.equal(view.getUint32(localOffset, true), 0x04034b50, 'local header signature')
    const localNameLength = view.getUint16(localOffset + 26, true)
    const localExtraLength = view.getUint16(localOffset + 28, true)
    const dataOffset = localOffset + 30 + localNameLength + localExtraLength
    entries.push({
      name, flags, method, time, date, crc, compressedSize, size, externalAttributes,
      data: bytes.subarray(dataOffset, dataOffset + size),
    })
    offset += 46 + nameLength + extraLength + commentLength
  }
  return entries
}

const text = (value: string) => new TextEncoder().encode(value)

test('crc32 matches the standard check vector and empty input', () => {
  assert.equal(crc32(text('123456789')), 0xcbf43926)
  assert.equal(crc32(new Uint8Array(0)), 0)
  assert.equal(crc32(text('hello')), 0x3610a686)
})

test('store ZIP is deterministic, uncompressed, UTF-8 and permission-normalised', async () => {
  const entries = [
    { path: 'README.md', data: text('# 周报\n') },
    { path: 'docs/示例 文档.md', data: text('中文内容') },
  ]
  const first = await buildStoreZip(entries)
  const second = await buildStoreZip([...entries].reverse())
  assert.deepEqual([...first], [...second], 'entry order and timestamps must be deterministic')
  const parsed = parseZip(first)
  assert.deepEqual(parsed.map(entry => entry.name), ['README.md', 'docs/', 'docs/示例 文档.md'])
  const docs = parsed.find(entry => entry.name === 'docs/示例 文档.md')
  assert.ok(docs)
  assert.equal(docs.flags & 0x0800, 0x0800, 'UTF-8 flag is set')
  assert.equal(docs.method, 0, 'store method, not deflate')
  assert.equal(docs.time, 0)
  assert.equal(docs.date, 0x21, 'fixed 1980-01-01 DOS date')
  assert.equal(docs.crc, crc32(text('中文内容')))
  assert.equal(docs.compressedSize, docs.size)
  assert.equal(new TextDecoder().decode(docs.data), '中文内容')
  assert.equal(docs.externalAttributes, (0o100644 << 16) >>> 0, 'files are 0644')
  const directory = parsed.find(entry => entry.name === 'docs/')
  assert.ok(directory)
  assert.equal(directory.externalAttributes, ((0o040755 << 16) | 0x10) >>> 0, 'directories are 0755')
  assert.equal(directory.size, 0)
})

test('empty directories are preserved and parent directories are generated', async () => {
  const zip = await buildStoreZip([
    { path: 'empty/', kind: 'dir' },
    { path: 'a/b/c.txt', data: text('c') },
  ])
  const names = parseZip(zip).map(entry => entry.name)
  assert.deepEqual(names, ['a/', 'a/b/', 'a/b/c.txt', 'empty/'])
  assert.equal(parseZip(zip).find(entry => entry.name === 'empty/')?.size, 0)
})

test('case variants are distinct paths while exact duplicates are rejected', async () => {
  const zip = await buildStoreZip([
    { path: 'A.txt', data: text('upper') },
    { path: 'a.txt', data: text('lower') },
  ])
  const parsed = parseZip(zip)
  assert.deepEqual(parsed.map(entry => entry.name), ['A.txt', 'a.txt'])
  assert.equal(new TextDecoder().decode(parsed.find(entry => entry.name === 'A.txt')?.data), 'upper')
  assert.equal(new TextDecoder().decode(parsed.find(entry => entry.name === 'a.txt')?.data), 'lower')
  await assert.rejects(
    buildStoreZip([{ path: 'same.txt', data: text('1') }, { path: './same.txt', data: text('2') }]),
    (error: unknown) => error instanceof ZipPathError && error.code === 'zip_path_duplicate',
  )
})

test('path safety rejects absolute paths, traversal, NUL and symlinks', () => {
  assert.equal(normalizeZipPath('./docs//a.txt'), 'docs/a.txt')
  assert.equal(normalizeZipPath('dir\\sub\\a.txt'), 'dir/sub/a.txt')
  assert.equal(normalizeZipPath('empty/', 'dir'), 'empty/')
  const cases: [string, string, string][] = [
    ['/etc/passwd', 'file', 'zip_path_absolute'],
    ['C:/Windows/a.txt', 'file', 'zip_path_absolute'],
    ['~/secret', 'file', 'zip_path_absolute'],
    ['../outside.txt', 'file', 'zip_path_traversal'],
    ['a/../../b.txt', 'file', 'zip_path_traversal'],
    ['a\u0000b.txt', 'file', 'zip_path_invalid'],
    ['link', 'symlink', 'zip_symlink'],
    ['', 'file', 'zip_path_empty'],
    ['.', 'file', 'zip_path_empty'],
  ]
  for (const [path, kind, code] of cases) {
    assert.throws(() => normalizeZipPath(path, kind as 'file' | 'dir' | 'symlink'), (error: unknown) => error instanceof ZipPathError && error.code === code, `${path} should be rejected`)
  }
})

test('filesToZipEntries strips the selected root folder and keeps nested paths', () => {
  const file = (name: string, relativePath: string) => {
    const created = new File([text(name)], name)
    Object.defineProperty(created, 'webkitRelativePath', { value: relativePath })
    return created
  }
  const entries = filesToZipEntries([
    file('a.txt', 'weekly/a.txt'),
    file('b.md', 'weekly/docs/b.md'),
  ])
  assert.deepEqual(entries.map(entry => entry.path), ['a.txt', 'docs/b.md'])
  const flat = filesToZipEntries([new File([text('x')], 'single.txt')])
  assert.deepEqual(flat.map(entry => entry.path), ['single.txt'])
})

test('createStoreZip returns an application/zip Blob with the same bytes', async () => {
  const blob = await createStoreZip([{ path: 'a.txt', data: text('a') }])
  assert.equal(blob.type, 'application/zip')
  const bytes = new Uint8Array(await blob.arrayBuffer())
  assert.deepEqual([...bytes], [...(await buildStoreZip([{ path: 'a.txt', data: text('a') }]))])
})
