// 浏览器 ZIP 分片上传编排：指纹 → 会话 → 逐片上传 → complete。
//
// 浏览器只与本实例 API 通信，不直连对象存储（§10.7）。上传会话按
// `workId + zip SHA-256` 存 localStorage：用户刷新后重新选择同一文件夹（同字节
// 指纹）即可用 GET /api/transfers/uploads/{id} 续传；complete 成功才清会话。
// 单文件 ≤10MiB 仍走 createVersion(artifact)；其余走 multipart。
import type { CreateUploadInput, UploadComplete, UploadPartResult, UploadSession, UploadStatus } from './api-types.ts'

export const SINGLE_UPLOAD_LIMIT = 10 * 1024 * 1024
export const MULTIPART_PART_SIZE = 5 * 1024 * 1024
const MAX_PART_RETRIES = 3

export type UploadPlan = { mode: 'artifact' } | { mode: 'multipart'; partSize: number }

/** 单文件 ≤10MiB 走旧单文件路径；文件夹、多文件与更大文件走分片。 */
export function planUpload(input: { kind: 'file' | 'folder'; size: number }): UploadPlan {
  if (input.kind === 'file' && input.size <= SINGLE_UPLOAD_LIMIT) return { mode: 'artifact' }
  return { mode: 'multipart', partSize: MULTIPART_PART_SIZE }
}

export type UploadPhase = 'hashing' | 'creating' | 'uploading' | 'completing'

export type UploadProgress = {
  phase: UploadPhase
  partNo: number
  partCount: number
  uploadedParts: number
  resumed: boolean
}

export type StoredUpload = {
  uploadId: string
  workId: string
  filename: string
  sha256: string
  size: number
  partSize: number
  partCount: number
  receivedParts: number[]
  updatedAt: string
}

export type UploadStore = {
  load(key: string): StoredUpload | null
  save(key: string, value: StoredUpload): void
  clear(key: string): void
  list(workId: string): StoredUpload[]
}

export type MultipartApi = {
  createUpload(input: CreateUploadInput): Promise<UploadSession>
  uploadPart(uploadId: string, partNo: number, data: Blob, sha256Hex: string): Promise<UploadPartResult>
  completeUpload(uploadId: string, input: { sha256: string; size: number }): Promise<UploadComplete>
  uploadStatus(uploadId: string): Promise<UploadStatus>
}

export class UploadError extends Error {
  readonly code: string

  constructor(code: string, message: string) {
    super(message)
    this.name = 'UploadError'
    this.code = code
  }
}

export function uploadStoreKey(workId: string, sha256: string): string {
  return `yaji.upload.${workId}.${sha256}`
}

export async function sha256Hex(data: Blob | Uint8Array): Promise<string> {
  const subtle = typeof crypto !== 'undefined' ? crypto.subtle : undefined
  if (!subtle) throw new UploadError('sha256_unavailable', '浏览器不支持 SHA-256，无法校验作品包。')
  const bytes = data instanceof Uint8Array ? data : new Uint8Array(await data.arrayBuffer())
  const digest = await subtle.digest('SHA-256', bytes.slice().buffer)
  return [...new Uint8Array(digest)].map(byte => byte.toString(16).padStart(2, '0')).join('')
}

function isStoredUpload(value: unknown): value is StoredUpload {
  if (typeof value !== 'object' || value === null) return false
  const record = value as Record<string, unknown>
  return typeof record.uploadId === 'string' && typeof record.sha256 === 'string' &&
    typeof record.partSize === 'number' && typeof record.partCount === 'number' &&
    Array.isArray(record.receivedParts)
}

/** localStorage 实现；浏览器不可用时静默退化为无断点（不阻断上传）。 */
export const localStorageUploadStore: UploadStore = {
  load(key) {
    if (typeof localStorage === 'undefined') return null
    try {
      const raw = localStorage.getItem(key)
      if (!raw) return null
      const parsed: unknown = JSON.parse(raw)
      return isStoredUpload(parsed) ? parsed : null
    } catch {
      return null
    }
  },
  save(key, value) {
    if (typeof localStorage === 'undefined') return
    try { localStorage.setItem(key, JSON.stringify(value)) } catch { /* 容量/隐私模式失败不阻断 */ }
  },
  clear(key) {
    if (typeof localStorage === 'undefined') return
    try { localStorage.removeItem(key) } catch { /* ignore */ }
  },
  list(workId) {
    if (typeof localStorage === 'undefined') return []
    const prefix = `yaji.upload.${workId}.`
    const result: StoredUpload[] = []
    try {
      for (let index = 0; index < localStorage.length; index += 1) {
        const key = localStorage.key(index)
        if (!key?.startsWith(prefix)) continue
        const value = localStorageUploadStore.load(key)
        if (value) result.push(value)
      }
    } catch {
      return []
    }
    return result
  },
}

export function listStoredUploads(workId: string, store: UploadStore = localStorageUploadStore): StoredUpload[] {
  return store.list(workId)
}

function chunkOf(blob: Blob, partNo: number, partSize: number): Blob {
  const start = (partNo - 1) * partSize
  return blob.slice(start, Math.min(blob.size, start + partSize))
}

function delay(ms: number): Promise<void> {
  return new Promise(resolve => setTimeout(resolve, ms))
}

export type UploadZipOptions = {
  workId: string
  blob: Blob
  filename: string
  api: MultipartApi
  store?: UploadStore
  partSize?: number
  onProgress?: (progress: UploadProgress) => void
  retryDelayMs?: number
  /** 测试注入；默认 SHA-256。 */
  digest?: (data: Blob | Uint8Array) => Promise<string>
}

/**
 * 上传 ZIP 并返回 completed 会话。返回后调用方用 uploadId 调 createVersion。
 * 续传：同 workId+sha256 的旧会话仍有效时，只补传 missingParts；会话过期自动重建。
 */
export async function uploadZipMultipart(options: UploadZipOptions): Promise<UploadComplete> {
  const { workId, blob, filename, api } = options
  const store = options.store ?? localStorageUploadStore
  const digest = options.digest ?? sha256Hex
  const retryDelayMs = options.retryDelayMs ?? 200
  options.onProgress?.({ phase: 'hashing', partNo: 0, partCount: 0, uploadedParts: 0, resumed: false })
  const sha256 = await digest(blob)
  const storeKey = uploadStoreKey(workId, sha256)
  const requestedPartSize = options.partSize ?? MULTIPART_PART_SIZE

  let session: UploadSession | null = null
  let received: number[] = []
  let resumed = false
  const stored = store.load(storeKey)
  if (stored && stored.sha256 === sha256 && stored.size === blob.size) {
    try {
      const status = await api.uploadStatus(stored.uploadId)
      if (status.status === 'uploaded' || status.status === 'completed') {
        store.clear(storeKey)
        return { uploadId: stored.uploadId, status: 'uploaded', sha256, size: blob.size }
      }
      if (status.status !== 'expired') {
        session = {
          uploadId: stored.uploadId, mode: 'multipart', partSize: status.partSize ?? stored.partSize,
          partCount: status.partCount || stored.partCount, parts: [], url: null, method: 'PUT', headers: {}, expiresAt: status.expiresAt,
        }
        received = [...status.receivedParts]
        resumed = received.length > 0
        store.save(storeKey, { ...stored, receivedParts: received, updatedAt: new Date().toISOString() })
      } else {
        store.clear(storeKey)
      }
    } catch {
      store.clear(storeKey)
    }
  }

  if (!session) {
    options.onProgress?.({ phase: 'creating', partNo: 0, partCount: 0, uploadedParts: 0, resumed: false })
    session = await api.createUpload({ filename, size: blob.size, sha256, mode: 'multipart', partSize: requestedPartSize })
    if (session.mode !== 'multipart') throw new UploadError('upload_mode_mismatch', '服务端没有返回分片上传会话。')
    // create 响应可能只是计划分片，不当作已收；已收分片以 uploadPart 返回或
    // GET status 的 receivedParts 为准。
    received = []
    store.save(storeKey, {
      uploadId: session.uploadId, workId, filename, sha256, size: blob.size,
      partSize: session.partSize ?? requestedPartSize, partCount: session.partCount,
      receivedParts: received, updatedAt: new Date().toISOString(),
    })
  }

  const partSize = session.partSize ?? requestedPartSize
  const partCount = session.partCount || Math.ceil(blob.size / partSize)
  const uploaded = new Set(received)
  const report = (phase: UploadPhase, partNo: number): void => {
    options.onProgress?.({ phase, partNo, partCount, uploadedParts: uploaded.size, resumed })
  }

  for (let partNo = 1; partNo <= partCount; partNo += 1) {
    if (uploaded.has(partNo)) continue
    const chunk = chunkOf(blob, partNo, partSize)
    const partSha = await digest(chunk)
    let lastError: unknown = null
    for (let attempt = 0; attempt < MAX_PART_RETRIES; attempt += 1) {
      try {
        const result = await api.uploadPart(session.uploadId, partNo, chunk, partSha)
        for (const value of result.receivedParts) uploaded.add(value)
        uploaded.add(result.partNo || partNo)
        lastError = null
        break
      } catch (error) {
        lastError = error
        if (attempt < MAX_PART_RETRIES - 1 && retryDelayMs > 0) await delay(retryDelayMs * (attempt + 1))
      }
    }
    if (lastError) {
      store.save(storeKey, {
        uploadId: session.uploadId, workId, filename, sha256, size: blob.size, partSize, partCount,
        receivedParts: [...uploaded].sort((left, right) => left - right), updatedAt: new Date().toISOString(),
      })
      throw lastError
    }
    store.save(storeKey, {
      uploadId: session.uploadId, workId, filename, sha256, size: blob.size, partSize, partCount,
      receivedParts: [...uploaded].sort((left, right) => left - right), updatedAt: new Date().toISOString(),
    })
    report('uploading', partNo)
  }

  report('completing', 0)
  const complete = await api.completeUpload(session.uploadId, { sha256, size: blob.size })
  store.clear(storeKey)
  return complete
}
