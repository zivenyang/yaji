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

export function newTopicIssue(title: string, body: string, versionContextId?: string): TopicIssueInput | null {
  title = title.trim()
  body = body.trim()
  const size = Array.from(title).length
  if (size < 2 || size > 120 || Array.from(body).length > 8000) return null
  return { action: 'create', title, ...(body ? { body } : {}), ...(versionContextId ? { versionContextId } : {}), confirmed: true }
}
