import assert from 'node:assert/strict'
import test from 'node:test'
import {
  MULTIPART_PART_SIZE, SINGLE_UPLOAD_LIMIT, UploadError, localStorageUploadStore, planUpload, sha256Hex,
  uploadStoreKey, uploadZipMultipart, type MultipartApi, type StoredUpload, type UploadProgress, type UploadStore,
} from '../src/lib/multipart-upload.ts'
import type { CreateUploadInput, UploadComplete, UploadPartResult, UploadSession, UploadStatus } from '../src/lib/api-types.ts'

function memoryStore(seed: StoredUpload[] = []): UploadStore & { data: Map<string, StoredUpload> } {
  const data = new Map<string, StoredUpload>()
  for (const value of seed) data.set(uploadStoreKey(value.workId, value.sha256), value)
  return {
    data,
    load: key => data.get(key) ?? null,
    save: (key, value) => { data.set(key, value) },
    clear: key => { data.delete(key) },
    list: workId => [...data.values()].filter(value => value.workId === workId),
  }
}

type ApiCalls = {
  created: CreateUploadInput[]
  parts: { partNo: number; text: string; sha256: string }[]
  completed: { uploadId: string; sha256: string; size: number }[]
}

function fakeApi(overrides: Partial<MultipartApi> = {}): { api: MultipartApi; calls: ApiCalls } {
  const calls: ApiCalls = { created: [], parts: [], completed: [] }
  const api: MultipartApi = {
    async createUpload(input) {
      calls.created.push(input)
      return {
        uploadId: 'up_1', mode: 'multipart', partSize: input.partSize ?? MULTIPART_PART_SIZE,
        partCount: Math.ceil(input.size / (input.partSize ?? MULTIPART_PART_SIZE)),
        parts: [], url: null, method: 'PUT', headers: {}, expiresAt: '2026-12-01T11:00:00Z',
      } satisfies UploadSession
    },
    async uploadPart(uploadId, partNo, data, sha256HexValue): Promise<UploadPartResult> {
      const text = await data.text()
      calls.parts.push({ partNo, text, sha256: sha256HexValue })
      return { partNo, size: data.size, sha256: sha256HexValue, receivedParts: [partNo] }
    },
    async completeUpload(uploadId, input): Promise<UploadComplete> {
      calls.completed.push({ uploadId, ...input })
      return { uploadId, status: 'uploaded', sha256: input.sha256, size: input.size }
    },
    async uploadStatus(uploadId): Promise<UploadStatus> {
      return { mode: 'multipart', partSize: 2, partCount: 3, receivedParts: [], missingParts: [1, 2, 3], sha256: null, size: 0, status: 'uploading', expiresAt: null }
    },
    ...overrides,
  }
  return { api, calls }
}

test('upload plan keeps ≤10MiB single files on the artifact path and everything else multipart', () => {
  assert.deepEqual(planUpload({ kind: 'file', size: SINGLE_UPLOAD_LIMIT }), { mode: 'artifact' })
  assert.deepEqual(planUpload({ kind: 'file', size: SINGLE_UPLOAD_LIMIT + 1 }), { mode: 'multipart', partSize: MULTIPART_PART_SIZE })
  assert.deepEqual(planUpload({ kind: 'folder', size: 10 }), { mode: 'multipart', partSize: MULTIPART_PART_SIZE })
  assert.equal(MULTIPART_PART_SIZE, 5 * 1024 * 1024)
})

test('sha256Hex matches the known vector and part digests are 64 hex characters', async () => {
  assert.equal(await sha256Hex(new Blob(['abc'])), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
  assert.equal(await sha256Hex(new Uint8Array([97, 98, 99])), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
})

test('multipart upload hashes the whole ZIP, slices parts, reports progress and clears the session', async () => {
  const { api, calls } = fakeApi()
  const store = memoryStore()
  const progress: UploadProgress[] = []
  const result = await uploadZipMultipart({
    workId: 'wk_1', blob: new Blob(['abcde']), filename: 'weekly.zip', api, store, partSize: 2,
    onProgress: value => progress.push(value),
  })
  assert.equal(result.status, 'uploaded')
  assert.equal(calls.created.length, 1)
  assert.equal(calls.created[0].mode, 'multipart')
  assert.equal(calls.created[0].sha256.length, 64)
  assert.equal(calls.created[0].size, 5)
  assert.deepEqual(calls.parts.map(part => part.partNo), [1, 2, 3])
  assert.deepEqual(calls.parts.map(part => part.text), ['ab', 'cd', 'e'])
  for (const part of calls.parts) assert.match(part.sha256, /^[a-f0-9]{64}$/)
  assert.equal(new Set(calls.parts.map(part => part.sha256)).size, 3, 'each part is hashed separately')
  assert.deepEqual(calls.completed, [{ uploadId: 'up_1', sha256: calls.created[0].sha256, size: 5 }])
  assert.deepEqual(progress.map(item => item.phase), ['hashing', 'creating', 'uploading', 'uploading', 'uploading', 'completing'])
  assert.equal(progress.at(-2)?.uploadedParts, 3)
  assert.equal(store.data.size, 0, 'completed upload clears the resume session')
})

test('a stored session resumes with GET status and only uploads missing parts', async () => {
  const sha = 'a'.repeat(64)
  const stored: StoredUpload = {
    uploadId: 'up_old', workId: 'wk_1', filename: 'weekly.zip', sha256: sha, size: 5,
    partSize: 2, partCount: 3, receivedParts: [1], updatedAt: '2026-12-01T10:00:00Z',
  }
  const store = memoryStore([stored])
  const { api, calls } = fakeApi({
    async uploadStatus(): Promise<UploadStatus> {
      return { mode: 'multipart', partSize: 2, partCount: 3, receivedParts: [1], missingParts: [2, 3], sha256: null, size: 5, status: 'uploading', expiresAt: null }
    },
  })
  const progress: UploadProgress[] = []
  const result = await uploadZipMultipart({
    workId: 'wk_1', blob: new Blob(['abcde']), filename: 'weekly.zip', api, store,
    digest: async () => sha, onProgress: value => progress.push(value), retryDelayMs: 0,
  })
  assert.equal(result.status, 'uploaded')
  assert.equal(calls.created.length, 0, 'resume must not create a second upload session')
  assert.deepEqual(calls.parts.map(part => part.partNo), [2, 3])
  assert.equal(progress.find(item => item.phase === 'uploading')?.resumed, true)
  assert.deepEqual(calls.completed, [{ uploadId: 'up_old', sha256: sha, size: 5 }])
  assert.equal(store.data.size, 0)
})

test('a part failure is retried up to three attempts before succeeding', async () => {
  let attempts = 0
  let partTwoFailures = 0
  const { api, calls } = fakeApi({
    async uploadPart(uploadId, partNo, data, partSha) {
      attempts += 1
      if (partNo === 2 && partTwoFailures < 2) {
        partTwoFailures += 1
        throw new UploadError('upload_part_mismatch', '分片摘要不匹配')
      }
      calls.parts.push({ partNo, text: await data.text(), sha256: partSha })
      return { partNo, size: data.size, sha256: partSha, receivedParts: [partNo] }
    },
  })
  const result = await uploadZipMultipart({
    workId: 'wk_1', blob: new Blob(['abcde']), filename: 'weekly.zip', api, store: memoryStore(), partSize: 2, retryDelayMs: 0,
  })
  assert.equal(result.status, 'uploaded')
  assert.equal(attempts, 5, 'part 2 retried once after two failures, other parts upload once')
  assert.deepEqual(calls.parts.map(part => part.partNo), [1, 2, 3], 'the fake records successful parts only')
  assert.equal(calls.completed.length, 1)
})

test('expired sessions are recreated instead of resuming', async () => {
  const sha = 'b'.repeat(64)
  const store = memoryStore([{
    uploadId: 'up_expired', workId: 'wk_1', filename: 'weekly.zip', sha256: sha, size: 5,
    partSize: 2, partCount: 3, receivedParts: [1], updatedAt: '2026-12-01T09:00:00Z',
  }])
  const { api, calls } = fakeApi({
    async uploadStatus(): Promise<UploadStatus> {
      return { mode: 'multipart', partSize: 2, partCount: 3, receivedParts: [1], missingParts: [2, 3], sha256: null, size: 5, status: 'expired', expiresAt: null }
    },
  })
  const result = await uploadZipMultipart({
    workId: 'wk_1', blob: new Blob(['abcde']), filename: 'weekly.zip', api, store, digest: async () => sha, partSize: 2, retryDelayMs: 0,
  })
  assert.equal(result.uploadId, 'up_1')
  assert.equal(calls.created.length, 1)
  assert.deepEqual(calls.parts.map(part => part.partNo), [1, 2, 3], 'the new session uploads every part')
})

test('an already-completed stored session returns without re-uploading', async () => {
  const sha = 'c'.repeat(64)
  const store = memoryStore([{
    uploadId: 'up_done', workId: 'wk_1', filename: 'weekly.zip', sha256: sha, size: 5,
    partSize: 2, partCount: 3, receivedParts: [1, 2, 3], updatedAt: '2026-12-01T09:00:00Z',
  }])
  const { api, calls } = fakeApi({
    async uploadStatus(): Promise<UploadStatus> {
      return { mode: 'multipart', partSize: 2, partCount: 3, receivedParts: [1, 2, 3], missingParts: [], sha256: sha, size: 5, status: 'uploaded', expiresAt: null }
    },
  })
  const result = await uploadZipMultipart({ workId: 'wk_1', blob: new Blob(['abcde']), filename: 'weekly.zip', api, store, digest: async () => sha, retryDelayMs: 0 })
  assert.deepEqual(result, { uploadId: 'up_done', status: 'uploaded', sha256: sha, size: 5 })
  assert.equal(calls.created.length, 0)
  assert.equal(calls.completed.length, 0)
  assert.equal(store.data.size, 0)
})

test('localStorage store tolerates missing storage and round-trips sessions', () => {
  const globalObject = globalThis as unknown as { localStorage?: Storage }
  const original = globalObject.localStorage
  const entries = new Map<string, string>()
  globalObject.localStorage = {
    get length() { return entries.size },
    key: (index: number) => [...entries.keys()][index] ?? null,
    getItem: (key: string) => entries.get(key) ?? null,
    setItem: (key: string, value: string) => { entries.set(key, value) },
    removeItem: (key: string) => { entries.delete(key) },
    clear: () => { entries.clear() },
  } as Storage
  try {
    const value: StoredUpload = {
      uploadId: 'up_1', workId: 'wk_1', filename: '周报.zip', sha256: 'd'.repeat(64), size: 10,
      partSize: 5, partCount: 2, receivedParts: [1], updatedAt: '2026-12-01T10:00:00Z',
    }
    const key = uploadStoreKey('wk_1', value.sha256)
    localStorageUploadStore.save(key, value)
    assert.deepEqual(localStorageUploadStore.load(key), value)
    assert.deepEqual(localStorageUploadStore.list('wk_1'), [value])
    localStorageUploadStore.clear(key)
    assert.equal(localStorageUploadStore.load(key), null)
    entries.set(key, '{not-json')
    assert.equal(localStorageUploadStore.load(key), null)
  } finally {
    if (original === undefined) delete globalObject.localStorage
    else globalObject.localStorage = original
  }
})
