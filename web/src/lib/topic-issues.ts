import { checkIssueText } from './issue-text.ts'
import type { ApiError } from './api.ts'
import type { Issue, LinkedIssue, TopicIssueInput } from './api-types.ts'

// A creator's own list can contain hidden or internal discussions. Only keep
// the identifying fields needed to choose a public issue in this work.
export function publicIssueChoices(workId: string, linked: LinkedIssue[], rows: Issue[]): LinkedIssue[] {
  const seen = new Set(linked.map(issue => issue.number))
  const choices: LinkedIssue[] = []
  for (const { id, workId: work, number, title, state, visibility, hidden } of rows) {
    if (work !== workId || visibility !== 'public' || hidden || !id || !title ||
        !Number.isSafeInteger(number) || number < 1 || seen.has(number)) continue
    choices.push({ id, number, title, state })
    seen.add(number)
  }
  return choices
}

export function prepareTopicIssue(title: string, body: string, versionContextId?: string) {
  title = title.trim()
  body = body.trim()
  const { valid, titleTooLong, bodyTooLong } = checkIssueText(title, body)
  const input: TopicIssueInput | null = valid
    ? { action: 'create', title, ...(body ? { body } : {}), ...(versionContextId ? { versionContextId } : {}), confirmed: true }
    : null
  return { input, titleTooLong, bodyTooLong }
}

export function topicIssueRecovery({ status, code }: Pick<ApiError, 'status' | 'code'>) {
  // A concurrent request can still commit even though processing is also a 409.
  if (code === 'processing' || code === 'retry_same_key') return 'retry'
  if (['outcome_unknown', 'idempotency_conflict', 'target_changed'].includes(code) || [401, 403, 404, 409, 410].includes(status)) return 'refresh'
  if (status === 0 || status >= 500) return 'retry'
  return 'edit'
}
