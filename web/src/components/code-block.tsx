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

export function CodeBlock({ code, language }: { code: string; language?: string }) {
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

  return <div className="overflow-hidden rounded-md border bg-muted/30">
    <div className="flex items-center justify-between gap-2 border-b bg-muted/50 px-2 py-1">
      <span className="font-mono text-[10px] uppercase tracking-wide text-muted-foreground">{normalized === 'text' ? 'TEXT' : normalized}</span>
      <Button type="button" size="icon-xs" variant="ghost" title={copied ? t('preview.code.copied') : t('preview.code.copy')} aria-label={copied ? t('preview.code.copied') : t('preview.code.copy')} onClick={() => void copy()}>
        {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
      </Button>
    </div>
    <div className="flex max-h-[32rem] overflow-auto">
      <pre aria-hidden="true" className="select-none border-r bg-muted/40 px-2 py-3 text-right font-mono text-xs leading-5 text-muted-foreground">{Array.from({ length: lineCount }, (_, i) => i + 1).join('\n')}</pre>
      <pre tabIndex={0} className="min-w-0 flex-1 overflow-visible px-3 py-3 font-mono text-xs leading-5 whitespace-pre" aria-label={t('preview.code.aria', { language: normalized })}><code>{tokens.map((token, index) => <span key={index} className={cn(tokenClass[token.kind])}>{token.text}</span>)}</code></pre>
    </div>
  </div>
}
