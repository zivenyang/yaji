import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  BookOpen,
  Check,
  ChevronLeft,
  ChevronRight,
  Code2,
  Copy,
  File,
  FileText,
  RefreshCw,
  Files,
  Minus,
  Plus,
  Search,
  Table2,
  X,
} from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { promptFileForVersion } from '@/lib/handoff'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { CodeBlock } from '@/components/code-block'
import { MarkdownView } from '@/components/markdown-view'
import { WorkCover, workKindIcons } from '@/components/work-cover'
import type { VersionFile, WorkCard, VersionView, ShowcaseExample } from '@/lib/api-types'
import { isCodeFilePath, isMarkdownFilePath, languageForPath } from '@/lib/code-highlight'
import { canReadVersionText } from '@/lib/download-access'
import {
  chapterTitle,
  inkColors,
  isTable,
  isTextFile,
  maxTableRows,
  orderedFiles,
  packageSummary,
  tableSample,
  type ExperienceProps,
} from '@/lib/experience'
import { formatFileSize } from '@/lib/file-size'
import { useI18n } from '@/lib/i18n-context'
import { workTypeLabel } from '@/lib/labels'
import { useApiQuery } from '@/lib/use-api'
import { readVersionFileText } from '@/lib/version-file'
import './experience.css'

type Work = { work: WorkCard; version: VersionView }

// A file path comes from the version's file list, never from a user-supplied URL.
export function Experience({
  work,
  version,
  selectedFile,
  onFile,
  exampleIndex,
  onExample,
  children,
}: ExperienceProps & { children?: ReactNode }) {
  const { t } = useI18n()
  const files = useMemo(() => orderedFiles(work.kind, version), [work.kind, version])
  const samples = version.showcase?.examples ?? []
  const index = samples[exampleIndex] ? exampleIndex : 0
  const current = files.find((f) => f.path === selectedFile) ?? files[0]
  const packageInfo = work.kind === 'mcp' || work.kind === 'plugin' || (work.kind === 'skill' && !!version.capability)
  const hasIntro = !!samples.length || !!packageInfo
  const intro = hasIntro && !selectedFile
  const [large, setLarge] = useState(false)
  const [sourcePath, setSourcePath] = useState('')
  const source = !!current && sourcePath === current.path
  const reader = !!current && (isMarkdownFilePath(current.path) || /\.txt$/i.test(current.path))
  const chapters = files.filter((f) => isMarkdownFilePath(f.path) || /\.txt$/i.test(f.path))
  const chapterIndex = chapters.indexOf(current)
  const Icon = work.kind ? workKindIcons[work.kind] : File
  const choose = (path: string) => {
    setSourcePath('')
    onFile(path)
  }
  if (children && !samples.length) return <>{children}</>
  const showFiles = !!current && !children && !intro
  const displayLabel =
    work.kind === 'prompt' ? t('view.prompt') : work.kind === 'bundle' ? t('view.materials') : t('creation.files')
  if (intro && samples.length)
    return (
      <div className="experience" data-kind={work.kind}>
        <div className="exp-display sample-stage">
          <WorkCover work={work} className="exp-backdrop" eager />
          <div className="exp-body" tabIndex={0} key={index}>
            <Outcome work={work} sample={samples[index]} index={index} total={samples.length} />
          </div>
          <div className="sample-actions">
            {samples.length > 1 && (
              <button type="button" onClick={() => onExample((index + 1) % samples.length)}>
                <RefreshCw />
                {t('view.changeExample')}
              </button>
            )}
            {(current || children) && (
              <button type="button" onClick={() => choose(current?.path || 'original')}>
                <FileText />
                {displayLabel}
              </button>
            )}
          </div>
        </div>
      </div>
    )
  return (
    <div className="experience" data-kind={work.kind}>
      <header className="exp-bar">
        {hasIntro ? (
          <div className="exp-toggle">
            <button aria-pressed={intro} onClick={() => choose('')}>
              {t(samples.length ? 'creation.example' : 'view.overview')}
            </button>
            {(current || children) && (
              <button aria-pressed={!intro} onClick={() => choose(current?.path || 'original')}>
                {displayLabel}
              </button>
            )}
          </div>
        ) : (
          <span className="exp-format">
            <Icon />
            {workTypeLabel(t, work.kind, work.docSubtype)}
          </span>
        )}
        <div className="exp-tools">
          {showFiles && reader && !source && (
            <button
              title={t('view.typeSize')}
              aria-label={t('view.typeSize')}
              aria-pressed={large}
              onClick={() => setLarge(!large)}
            >
              Aa{large ? <Minus /> : <Plus />}
            </button>
          )}
          {showFiles && (reader || isTable(current.path)) && (
            <button
              aria-pressed={source}
              aria-label={t(source ? 'preview.markdown.preview' : 'preview.markdown.source')}
              title={t(source ? 'preview.markdown.preview' : 'preview.markdown.source')}
              onClick={() => setSourcePath(source ? '' : current.path)}
            >
              {source ? <BookOpen /> : <Code2 />}
            </button>
          )}
        </div>
      </header>
      {showFiles && files.length > 1 && (
        <div className="exp-files">
          <label>
            <Files />
            <select
              value={current.path}
              aria-label={t(work.kind === 'doc' ? 'view.chapters' : 'view.contents')}
              onChange={(e) => choose(e.currentTarget.value)}
            >
              {files.map((file, i) => (
                <option key={file.path} value={file.path}>
                  {i + 1}. {work.kind === 'doc' ? chapterTitle(file) : file.path}
                </option>
              ))}
            </select>
          </label>
          {work.kind === 'doc' && chapterIndex >= 0 && chapters.length > 1 ? (
            <Pager index={chapterIndex} total={chapters.length} onChange={(i) => choose(chapters[i].path)} />
          ) : (
            <small>{formatFileSize(current.size)}</small>
          )}
        </div>
      )}
      <div className="exp-body" tabIndex={0} key={intro ? `example:${index}` : `file:${current?.path}:${source}`}>
        {intro ? (
          <Overview work={work} version={version} />
        ) : (
          children ||
          (current ? (
            <FileView file={current} work={work} version={version} source={source} large={large} />
          ) : (
            <div className="exp-empty">{t('preview.none')}</div>
          ))
        )}
      </div>
    </div>
  )
}

function Pager({ index, total, onChange }: { index: number; total: number; onChange: (i: number) => void }) {
  const { t } = useI18n()
  return (
    <div className="exp-pager" role="group" aria-label={t('view.chapters')}>
      <button aria-label={t('view.previous')} disabled={index === 0} onClick={() => onChange(index - 1)}>
        <ChevronLeft />
      </button>
      <span aria-live="polite">
        {index + 1} / {total}
      </span>
      <button aria-label={t('view.next')} disabled={index === total - 1} onClick={() => onChange(index + 1)}>
        <ChevronRight />
      </button>
    </div>
  )
}

function Swatches({ colors }: { colors: string[] }) {
  const { t } = useI18n()
  const [copied, setCopied] = useState('')
  const [fallback, setFallback] = useState('')
  if (colors.length < 2) return null
  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(value)
      setFallback('')
    } catch {
      setFallback(value)
      setCopied('')
    }
  }
  return (
    <div className="exp-palette">
      <div className="exp-swatches">
        {colors.map((color) => (
          <button
            key={color}
            style={{ backgroundColor: color }}
            aria-label={t('view.copyInk', { color })}
            title={color}
            onClick={() => void copy(color)}
          >
            <span>{copied === color ? <Check /> : color}</span>
          </button>
        ))}
      </div>
      <button className="exp-copy" onClick={() => void copy(colors.join(' '))}>
        {copied === colors.join(' ') ? <Check /> : <Copy />}
        {t(copied === colors.join(' ') ? 'common.copied' : 'view.copyPalette')}
      </button>
      {fallback && <input aria-label={t('view.ink')} readOnly value={fallback} onFocus={(e) => e.target.select()} />}
    </div>
  )
}

function Outcome({
  work,
  sample,
  index,
  total,
}: {
  work: WorkCard
  sample: ShowcaseExample
  index: number
  total: number
}) {
  const { t } = useI18n()
  const colors = inkColors(sample.after)
  const [compare, setCompare] = useState(
    () => (work.kind === 'skill' || work.kind === 'mcp') && window.matchMedia('(min-width: 60rem)').matches,
  )
  return (
    <article className="exp-sample">
      <div className="exp-mark">
        <span aria-live="polite">
          {t('creation.declared')}
          {total > 1 && `　${index + 1} / ${total}`}
        </span>
        {(work.kind === 'plugin' || work.kind === 'mcp') && <span>{t('view.noRun')}</span>}
      </div>
      <h2>{sample.label || work.title}</h2>
      {colors.length > 1 && <Swatches colors={colors} />}
      <div className="exp-pair" data-open={compare}>
        {compare && (
          <section>
            <h3>{t('creation.before')}</h3>
            <p>{sample.before}</p>
          </section>
        )}
        <section>
          {compare && <h3>{t('creation.after')}</h3>}
          <p>{sample.after}</p>
        </section>
      </div>
      <button type="button" className="exp-compare" aria-expanded={compare} onClick={() => setCompare((v) => !v)}>
        {compare ? <X /> : <BookOpen />}
        {t(compare ? 'view.hideInput' : 'creation.compare')}
      </button>
    </article>
  )
}

function Overview({ work, version }: Work) {
  const { t } = useI18n()
  const primary = version.files.find((f) =>
    work.kind === 'mcp' ? /(^|\/)server\.json$/i.test(f.path) : /(^|\/)plugin\.json$/i.test(f.path),
  )
  const info = packageSummary(primary)
  const capability = version.capability
  return (
    <div className="exp-display">
      <WorkCover work={work} className="exp-backdrop" eager />
      <article className="exp-sample">
        <div className="exp-mark">
          <span>{workTypeLabel(t, work.kind, work.docSubtype)}</span>
          <span>{t('view.noRun')}</span>
        </div>
        <h2>{work.title}</h2>
        <p>{capability?.task || work.summary}</p>
        {capability && (
          <div className="exp-pair" data-open="true">
            {(['input', 'output'] as const).map((key) => (
              <section key={key}>
                <h3>{t(`creation.${key}`)}</h3>
                <p>{capability[key]}</p>
              </section>
            ))}
          </div>
        )}
        {info && <p className="exp-mono">{[info.name, ...info.protocols].join('  ·  ')}</p>}
        {version.requirements.length > 0 && <p>{version.requirements.join(' · ')}</p>}
      </article>
    </div>
  )
}

type FileProps = Work & { file: VersionFile; source: boolean; large: boolean }
function FileView(props: FileProps) {
  const { file, work } = props
  const { t } = useI18n()
  const available = typeof file.text === 'string' || canReadVersionText(work)
  if (!isTextFile(file) || !available || file.size > 1024 * 1024)
    return (
      <div className="exp-empty">
        <File />
        <strong>{file.path}</strong>
        <span>{formatFileSize(file.size)}</span>
        <p>{t(!available ? 'files.readonlyDownloadDisabled' : 'view.noText')}</p>
      </div>
    )
  if (file.text !== undefined) return <FileContent {...props} text={file.text} />
  return <LoadText {...props} />
}
function LoadText(props: FileProps) {
  const { work, version, file } = props
  const query = useApiQuery(['experience', version.id, file.path], () => readVersionFileText(work, version, file.path))
  if (query.error) return <ErrorBlock error={query.error} onRetry={query.reload} />
  if (query.data === null) return <LoadingBlock />
  return <FileContent {...props} text={query.data} />
}
function FileContent({ text, file, work, version, source, large }: FileProps & { text: string }) {
  const { t } = useI18n()
  if (!text) return <div className="exp-empty">{t('files.emptyFile')}</div>
  if (!source && isTable(file.path)) return <TableView file={file} text={text} />
  if (source || (isCodeFilePath(file.path) && !isMarkdownFilePath(file.path)))
    return (
      <div className="exp-raw">
        <CodeBlock code={text} title={file.path} language={languageForPath(file.path)} />
      </div>
    )
  return (
    <article className="exp-reader" data-large={large} aria-label={t('preview.doc.aria')}>
      <WorkCover work={work} className="exp-cover" eager />
      <div className="exp-page">
        {work.kind === 'prompt' &&
          (promptFileForVersion(version)?.path ?? orderedFiles('prompt', version)[0]?.path) === file.path && (
            <div className="exp-byline">
              <span>{work.owner.displayName}</span>
              <PromptCopy text={text} />
            </div>
          )}
        {isMarkdownFilePath(file.path) ? (
          <MarkdownView text={text} />
        ) : (
          <p className="whitespace-pre-wrap wrap-anywhere">{text}</p>
        )}
      </div>
    </article>
  )
}
function PromptCopy({ text }: { text: string }) {
  const { t } = useI18n()
  const [status, setStatus] = useState<'idle' | 'copied' | 'manual'>('idle')
  async function copy() {
    try {
      await navigator.clipboard.writeText(text)
      setStatus('copied')
    } catch {
      setStatus('manual')
    }
  }
  return (
    <div className="copy-original">
      <button type="button" onClick={() => void copy()}>
        {status === 'copied' ? <Check /> : <Copy />}
        {t(status === 'copied' ? 'common.copied' : 'view.copyOriginal')}
      </button>
      {status === 'manual' && (
        <label>
          {t('common.copyFailed')}
          <textarea aria-label={t('view.prompt')} readOnly value={text} onFocus={(e) => e.currentTarget.select()} />
        </label>
      )}
    </div>
  )
}
function TableView({ file, text }: { file: VersionFile; text: string }) {
  const { t, language } = useI18n()
  const [filter, setFilter] = useState('')
  const [sort, setSort] = useState<{ column: number; dir: 1 | -1 } | null>(null)
  const data = useMemo(() => tableSample(text, /\.tsv$/i.test(file.path) ? '\t' : ','), [text, file.path])
  if (!data)
    return (
      <div className="exp-raw">
        <CodeBlock code={text} title={file.path} />
      </div>
    )
  const rows = data.rows.filter(
    (row) => !filter || row.some((cell) => cell.toLowerCase().includes(filter.trim().toLowerCase())),
  )
  const colors = inkColors(data.rows.flat().join(' '))
  if (sort) {
    const collator = new Intl.Collator(language, { numeric: true })
    rows.sort((a, b) => sort.dir * collator.compare(a[sort.column], b[sort.column]))
  }
  return (
    <section className="exp-table">
      <div className="exp-table-heading">
        <span>
          <Table2 />
          {t('view.rows', { count: rows.length })}
        </span>
        <label>
          <Search />
          <input
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            aria-label={t('view.filter')}
            placeholder={t('view.filter')}
          />
        </label>
      </div>
      {data.truncated && <p>{t('view.limited', { count: maxTableRows })}</p>}
      <Swatches colors={colors} />
      <div className="exp-scroll" tabIndex={0}>
        <table>
          <thead>
            <tr>
              {data.headers.map((cell, i) => {
                const Icon = sort?.column === i ? (sort.dir === 1 ? ArrowUp : ArrowDown) : ArrowUpDown
                return (
                  <th
                    scope="col"
                    key={i}
                    aria-sort={sort?.column !== i ? 'none' : sort.dir === 1 ? 'ascending' : 'descending'}
                  >
                    <button onClick={() => setSort({ column: i, dir: sort?.column === i && sort.dir === 1 ? -1 : 1 })}>
                      {cell || i + 1}
                      <Icon />
                    </button>
                  </th>
                )
              })}
            </tr>
          </thead>
          <tbody>
            {rows.map((row, i) => (
              <tr key={i}>
                {row.map((cell, index) => (
                  <td key={index}>
                    {/^#[0-9a-f]{6}$/i.test(cell) && <i style={{ backgroundColor: cell }} />}
                    {cell}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {rows.length === 0 && <p role="status">{t('view.noRows')}</p>}
    </section>
  )
}
