import { Check, Copy } from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { highlightCode, normalizeCodeLanguage, type CodeTokenKind } from '@/lib/code-highlight'
import { useI18n } from '@/lib/i18n-context'
import { cn } from '@/lib/utils'

const tokenClass: Record<CodeTokenKind, string> = {
  plain: '',
  comment: 'text-muted-foreground italic',
  string: 'text-emerald-700 dark:text-emerald-300',
  number: 'text-amber-700 dark:text-amber-300',
  keyword: 'text-sky-700 dark:text-sky-300',
  type: 'text-violet-700 dark:text-violet-300',
  function: 'text-blue-700 dark:text-blue-300',
  tag: 'text-rose-700 dark:text-rose-300',
  attr: 'text-cyan-800 dark:text-cyan-300',
  punctuation: 'text-muted-foreground',
}

export function CodeBlock({ code, language, title, fill = false, languageLabel }: { code: string; language?: string; title?: string; fill?: boolean; languageLabel?: string }) {
  const { t } = useI18n()
  const [copied, setCopied] = useState(false)
  const normalized = normalizeCodeLanguage(language)
  const tokens = highlightCode(code, normalized)
  const lineCount = code.split('\n').length

  async function copy() {
    try {
      await navigator.clipboard.writeText(code)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      setCopied(false)
    }
  }

  return <div className={cn('overflow-hidden rounded-md border bg-muted/30', fill && 'flex h-full min-h-0 flex-col')}>
    <div className="flex h-8 shrink-0 items-center gap-2 border-b bg-muted/50 px-2">
      {title ? <span className="min-w-0 flex-1 truncate font-mono text-[10px] text-muted-foreground" title={title}>{title}</span> : null}
      <span className={cn('font-mono text-[10px] uppercase tracking-wide text-muted-foreground', title ? 'shrink-0 text-[9px]' : 'flex-1')}>{languageLabel ?? (normalized === 'text' ? 'TEXT' : normalized)}</span>
      <Button type="button" size="icon-xs" variant="ghost" className="shrink-0" title={copied ? t('preview.code.copied') : t('preview.code.copy')} aria-label={copied ? t('preview.code.copied') : t('preview.code.copy')} onClick={() => void copy()}>
        {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
      </Button>
    </div>
    <div className={cn('flex min-h-0 overflow-auto', fill ? 'flex-1' : 'max-h-[32rem]')}>
      <pre aria-hidden="true" className="shrink-0 select-none border-r bg-muted/40 px-2 py-2.5 text-right font-mono text-xs leading-5 text-muted-foreground">{Array.from({ length: lineCount }, (_, i) => i + 1).join('\n')}</pre>
      <pre tabIndex={0} className="min-w-0 flex-1 overflow-visible px-3 py-2.5 font-mono text-xs leading-5 whitespace-pre" aria-label={t('preview.code.aria', { language: normalized })}><code>{tokens.map((token, index) => <span key={index} className={cn(tokenClass[token.kind])}>{token.text}</span>)}</code></pre>
    </div>
  </div>
}
