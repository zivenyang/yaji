import { BookOpen, Copy, Download, FileJson, FileText, Plug, Terminal } from 'lucide-react'
import { useState } from 'react'
import { Note } from '@/components/review-ui'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import {
  agentKitHref, claudeCommands, claudeMcpConfig, codexCommands, codexMcpConfig,
  llmAliasHref, llmsHref, mcpEndpoint, oauthResourceMetadata,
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
  return <section aria-labelledby="agent-connect-title" className="grid min-w-0 gap-6">
    <div className="grid min-w-0 gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="secondary"><Plug data-icon="inline-start" aria-hidden="true" />{t('connect.badge')}</Badge>
        <span className="text-xs text-muted-foreground">{t('connect.transport')}</span>
      </div>
      <h1 id="agent-connect-title" className="text-2xl font-semibold tracking-tight">{t('connect.title')}</h1>
      <p className="max-w-3xl text-sm leading-relaxed text-muted-foreground">{t('connect.subtitle')}</p>
      <p className="max-w-3xl text-sm leading-relaxed text-muted-foreground">{t('connect.noCli')}</p>
      <div className="flex flex-wrap gap-2">
        <Button asChild><a href={agentKitHref()} download><Download data-icon="inline-start" aria-hidden="true" />{t('connect.downloadKit')}</a></Button>
        <Button asChild variant="outline"><a href={llmsHref()} target="_blank" rel="noreferrer"><FileText data-icon="inline-start" aria-hidden="true" />{t('connect.openLlms')}</a></Button>
        <Button asChild variant="ghost"><a href={llmAliasHref()} target="_blank" rel="noreferrer"><BookOpen data-icon="inline-start" aria-hidden="true" />{t('connect.openLlmAlias')}</a></Button>
      </div>
    </div>

    <div className="grid min-w-0 gap-4 lg:grid-cols-2">
      <Card className="min-w-0">
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Plug aria-hidden="true" />{t('connect.endpointTitle')}</CardTitle>
          <CardDescription>{t('connect.endpointDescription')}</CardDescription>
        </CardHeader>
        <CardContent className="grid min-w-0 gap-4">
          <div className="grid gap-1">
            <span className="text-xs font-medium text-muted-foreground">{t('connect.endpointLabel')}</span>
            <code className="overflow-x-auto rounded-md bg-muted p-2 text-xs">{endpoint}</code>
          </div>
          <div className="grid gap-1">
            <span className="text-xs font-medium text-muted-foreground">{t('connect.oauthLabel')}</span>
            <code className="overflow-x-auto rounded-md bg-muted p-2 text-xs">{oauthResourceMetadata(origin)}</code>
          </div>
          <CopyBlock text={`${endpoint}\n${oauthResourceMetadata(origin)}`} label={t('connect.endpointLabel')} />
          <p className="text-xs leading-relaxed text-muted-foreground">{t('connect.oauthHint')}</p>
        </CardContent>
      </Card>

      <Card className="min-w-0">
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Download aria-hidden="true" />{t('connect.downloadTitle')}</CardTitle>
          <CardDescription>{t('connect.downloadDescription')}</CardDescription>
        </CardHeader>
        <CardContent className="grid min-w-0 gap-3">
          <Button asChild variant="default" className="w-full justify-start"><a href={agentKitHref()} download><Download data-icon="inline-start" aria-hidden="true" />{t('connect.downloadKit')}</a></Button>
          <Button asChild variant="outline" className="w-full justify-start"><a href={llmsHref()} target="_blank" rel="noreferrer"><FileText data-icon="inline-start" aria-hidden="true" />{t('connect.downloadLlms')}</a></Button>
          <Button asChild variant="outline" className="w-full justify-start"><a href={llmAliasHref()} target="_blank" rel="noreferrer"><FileJson data-icon="inline-start" aria-hidden="true" />{t('connect.downloadLlmAlias')}</a></Button>
          <p className="text-xs leading-relaxed text-muted-foreground">{t('connect.kitIncludes')}</p>
        </CardContent>
      </Card>
    </div>

    <div className="grid min-w-0 gap-4 lg:grid-cols-2">
      <Card className="min-w-0">
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Terminal aria-hidden="true" />{t('connect.claudeTitle')}</CardTitle>
          <CardDescription>{t('connect.claudeDescription')}</CardDescription>
        </CardHeader>
        <CardContent className="grid min-w-0 gap-3">
          <CopyBlock text={claudeCommands(origin)} label={t('connect.claudeTitle')} />
          <p className="text-xs leading-relaxed text-muted-foreground">{t('connect.claudeNote')}</p>
          <details className="rounded-md border p-3 text-xs">
            <summary className="cursor-pointer font-medium">{t('connect.projectConfig')}</summary>
            <div className="mt-2"><CopyBlock text={claudeMcpConfig(origin)} label={t('connect.claudeTitle')} /></div>
          </details>
        </CardContent>
      </Card>

      <Card className="min-w-0">
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Terminal aria-hidden="true" />{t('connect.codexTitle')}</CardTitle>
          <CardDescription>{t('connect.codexDescription')}</CardDescription>
        </CardHeader>
        <CardContent className="grid min-w-0 gap-3">
          <CopyBlock text={codexCommands(origin)} label={t('connect.codexTitle')} />
          <p className="text-xs leading-relaxed text-muted-foreground">{t('connect.codexNote')}</p>
          <details className="rounded-md border p-3 text-xs">
            <summary className="cursor-pointer font-medium">{t('connect.codexProjectConfig')}</summary>
            <div className="mt-2"><CopyBlock text={codexMcpConfig(origin)} label={t('connect.codexTitle')} /></div>
          </details>
        </CardContent>
      </Card>
    </div>

    <Note title={t('connect.securityTitle')}>
      <span className="leading-relaxed">{t('connect.securityBody')}</span>
    </Note>
  </section>
}

