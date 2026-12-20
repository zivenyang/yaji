export const issueTextLimits = { titleMin: 2, titleMax: 120, bodyMax: 8000 } as const

// Match the API's Unicode code point counts. Native maxLength counts UTF-16
// code units and can silently discard the end of a valid title or body.
export function checkIssueText(title: string, body: string) {
  const length = Array.from(title.trim()).length
  const titleTooLong = length > issueTextLimits.titleMax
  const bodyTooLong = Array.from(body).length > issueTextLimits.bodyMax
  return { valid: length >= issueTextLimits.titleMin && !titleTooLong && !bodyTooLong, titleTooLong, bodyTooLong }
}
