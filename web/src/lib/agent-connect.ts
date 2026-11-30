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
  return `${normalizeOrigin(origin)}/.well-known/oauth-protected-resource`
}

export function claudeMcpConfig(origin: string): string {
  return JSON.stringify({ mcpServers: { yaji: { type: 'http', url: mcpEndpoint(origin) } } }, null, 2)
}

export function claudeCommands(origin: string): string {
  return `claude mcp add --transport http --scope local yaji ${mcpEndpoint(origin)}\nclaude mcp login yaji`
}

export function codexMcpConfig(origin: string): string {
  return `[mcp_servers.yaji]\nurl = "${mcpEndpoint(origin)}"`
}

export function codexCommands(origin: string): string {
  return `codex mcp add yaji --url ${mcpEndpoint(origin)} --oauth-client-registration dcr\ncodex mcp login yaji --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'`
}

export function agentKitHref(): string {
  return '/agent-kit/yaji-agent-kit.zip'
}

export function llmsHref(): string {
  return '/llms.txt'
}

export function llmAliasHref(): string {
  return '/llm.txt'
}
