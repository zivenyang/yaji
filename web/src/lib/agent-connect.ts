// Pure helpers for the Agent connection page. The page is intentionally
// static: it reads the current origin at render time so the same build works
// on localhost, an intranet host, or a public deployment without a server-side
// template. No credential is ever generated or embedded here.
export function normalizeOrigin(origin: string): string {
  return origin.trim().replace(/\/+$/, '')
}

export function mcpEndpoint(origin: string): string {
  return `${normalizeOrigin(origin)}/mcp`
}

export function oauthResourceMetadata(origin: string): string {
  return `${normalizeOrigin(origin)}/.well-known/oauth-protected-resource/mcp`
}

export const profiles = ['use', 'publish', 'maintain', 'full'] as const
export type AgentProfile = typeof profiles[number]

// Keep the same headers on the OAuth registration and the actual connection.
function connectionHeaders(mode: AgentProfile): Record<string, string> {
  const headers: Record<string, string> = { 'X-Yaji-Profile': mode }
  if (mode === 'publish' || mode === 'maintain') headers['X-Yaji-Require-Snapshot'] = '1'
  return headers
}

export function claudeMcpConfig(origin: string, mode: AgentProfile = 'use'): string {
  return JSON.stringify({ mcpServers: { yaji: { type: 'http', url: mcpEndpoint(origin), headers: connectionHeaders(mode) } } }, null, 2)
}

export function claudeCommands(origin: string, mode: AgentProfile = 'use'): string {
  const args = Object.entries(connectionHeaders(mode)).map(([key, value]) => `--header "${key}: ${value}"`).join(' ')
  return `claude mcp add --transport http --scope local yaji ${mcpEndpoint(origin)} ${args}\nclaude mcp login yaji`
}

export function codexMcpConfig(origin: string, mode: AgentProfile = 'use'): string {
  const headers = Object.entries(connectionHeaders(mode)).map(([key, value]) => `"${key}" = "${value}"`).join(', ')
  return `[mcp_servers.yaji]\nurl = "${mcpEndpoint(origin)}"\nhttp_headers = { ${headers} }`
}

export function codexLoginCommand(mode: AgentProfile): string {
  const scopes = mode === 'use' ? 'yaji:read' : mode === 'publish' ? 'yaji:read,yaji:publish' : 'yaji:read,yaji:social,yaji:feedback,yaji:publish'
  return `codex mcp login yaji --oauth-client-registration dcr --scopes '${scopes}'`
}

export function agentKitHref(): string {
  return '/agent-kit/yaji-agent-kit.zip'
}

export function llmsHref(): string {
  return '/llms.txt'
}
