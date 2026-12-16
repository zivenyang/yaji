import { Copy, Download, FileText, Plug } from 'lucide-react'
import { useState } from 'react'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { Button } from '@/components/ui/button'
import {
  agentKitHref, claudeCommands, claudeMcpConfig, codexLoginCommand, codexMcpConfig,
  llmsHref, mcpEndpoint, oauthResourceMetadata, profiles, type AgentProfile,
} from '@/lib/agent-connect'
import { useI18n } from '@/lib/i18n-context'

function CopyBlock({ text, label }: { text: string; label: string }) {
  const { t } = useI18n()
  const [status, setStatus] = useState<'copied' | 'failed' | null>(null)
  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
      setStatus('copied')
    } catch {
      setStatus('failed')
    }
  }
  return <div className="grid min-w-0 gap-2">
    <pre className="max-w-full overflow-x-auto rounded-lg border bg-muted/40 p-3 text-xs leading-relaxed whitespace-pre-wrap break-words"><code>{text}</code></pre>
    <div className="flex flex-wrap items-center gap-2">
      <Button type="button" size="sm" variant="outline" onClick={() => void copy()} aria-label={`${t('connect.copy')}: ${label}`}>
        <Copy data-icon="inline-start" aria-hidden="true" />{status === 'copied' ? t('connect.copied') : t('connect.copy')}
      </Button>
      {status === 'failed' ? <span role="status" className="text-xs text-muted-foreground">{t('connect.copyFailed')}</span> : null}
    </div>
  </div>
}

export function AgentConnectPage() {
  const { t } = useI18n()
  const origin = typeof window === 'undefined' ? '' : window.location.origin
  const endpoint = mcpEndpoint(origin)
  const [mode, setMode] = useState<AgentProfile>('maintain')
  return <section aria-labelledby="agent-connect-title" className="mx-auto grid min-w-0 max-w-3xl gap-7 pt-4 sm:pt-10">
    <header className="grid gap-3">
      <h1 id="agent-connect-title" className="text-2xl font-semibold tracking-tight sm:text-3xl">{t('connect.title')}</h1>
      <p className="text-sm leading-relaxed text-muted-foreground">{t('connect.subtitle')}</p>
    </header>
    <section className="grid gap-3" aria-label={t('connect.profile')}>
      <h2 className="font-semibold">{t('connect.profile')}</h2>
      <div className="flex flex-wrap gap-2">
        {profiles.map(item => <Button type="button" size="sm" className="rounded-full px-4" key={item} aria-pressed={item === mode} variant={item === mode ? 'default' : 'secondary'} onClick={() => setMode(item)}>{t(`connect.mode.${item}`)}</Button>)}
      </div>
      <p className="text-sm text-muted-foreground" aria-live="polite">{t(`connect.hint.${mode}`)} {t('connect.scopes')}</p>
    </section>
    <Tabs defaultValue="claude" className="min-w-0 gap-4 rounded-2xl border bg-card p-4 sm:p-6">
      <TabsList variant="line" className="max-w-full flex-wrap" aria-label={t('nav.connect')}>
        <TabsTrigger value="claude">{t('connect.claudeTitle')}</TabsTrigger>
        <TabsTrigger value="codex">{t('connect.codexTitle')}</TabsTrigger>
        <TabsTrigger value="remote"><Plug aria-hidden="true" /> MCP</TabsTrigger>
      </TabsList>
      <TabsContent value="claude" className="grid min-w-0 gap-4 text-sm">
        <p>{t('connect.claudeDescription')}</p>
        <CopyBlock key={mode} text={claudeCommands(origin, mode)} label={t('connect.claudeTitle')} />
        <details className="min-w-0 text-xs"><summary className="cursor-pointer font-medium">{t('connect.projectConfig')}</summary>
          <div className="mt-3"><CopyBlock key={mode} text={claudeMcpConfig(origin, mode)} label={t('connect.projectConfig')} /></div>
        </details>
      </TabsContent>
      <TabsContent value="codex" className="grid min-w-0 gap-4 text-sm">
        <p>{t('connect.configFirst')}</p>
        <CopyBlock key={mode} text={codexMcpConfig(origin, mode)} label={t('connect.codexProjectConfig')} />
        <CopyBlock key={`login-${mode}`} text={codexLoginCommand(mode)} label={t('connect.codexTitle')} />
      </TabsContent>
      <TabsContent value="remote" className="grid min-w-0 gap-3 text-sm">
        <p>{t('connect.endpointLabel')}</p><CopyBlock text={endpoint} label={t('connect.endpointLabel')} />
        <CopyBlock key={mode} text={`X-Yaji-Profile: ${mode}`} label={t('connect.profile')} />
        <p>{t('connect.oauthLabel')}</p><CopyBlock text={oauthResourceMetadata(origin)} label={t('connect.oauthLabel')} />
      </TabsContent>
      <p className="text-xs leading-relaxed text-muted-foreground">{t('connect.oauthHint')}</p>
    </Tabs>
    <div className="grid gap-3">
      <div className="flex flex-wrap gap-2">
        <Button asChild className="rounded-full"><a href={agentKitHref()} download><Download aria-hidden="true" />{t('connect.downloadKit')}</a></Button>
        <Button asChild variant="ghost"><a href={llmsHref()} target="_blank" rel="noreferrer"><FileText aria-hidden="true" />{t('connect.openLlms')}</a></Button>
      </div>
      <p className="text-xs leading-relaxed text-muted-foreground">{t('connect.kitIncludes')}</p>
      <details className="text-sm"><summary className="cursor-pointer">{t('connect.securityTitle')}</summary><p className="mt-2 leading-relaxed text-muted-foreground">{t('connect.securityBody')}</p></details>
    </div>
  </section>
}
