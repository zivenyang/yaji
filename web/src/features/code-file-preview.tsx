import { CodeBlock } from '@/components/code-block'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import type { VersionView, WorkCard } from '@/lib/api-types'
import { languageForPath } from '@/lib/code-highlight'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'
import { useApiQuery } from '@/lib/use-api'
import { readVersionFileText } from '@/lib/version-file'

/** Highlighted read-only preview for a code file selected in a version. */
export function CodeFilePreview({ work, version, path, fill = false, languageLabel }: { work: WorkCard; version: VersionView; path: string; fill?: boolean; languageLabel?: string }) {
  const { t } = useI18n()
  const query = useApiQuery(['code-file-preview', work.id, version.id, path], () => readVersionFileText(work, version, path))
  if (query.loading) return <LoadingBlock label={t('preview.doc.loading')} />
  if (query.error) return <ErrorBlock error={query.error} title={t('preview.doc.failed')} onRetry={query.reload} />
  const code = query.data ?? ''
  if (!code) return <p className="text-sm text-muted-foreground">{t('preview.doc.empty')}</p>
  return <div className={cn('min-w-0', fill && 'h-full min-h-0')}>
    <CodeBlock code={code} language={languageForPath(path)} title={path} fill={fill} languageLabel={languageLabel} />
  </div>
}
