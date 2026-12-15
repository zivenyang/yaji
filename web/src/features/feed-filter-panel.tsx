import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { SheetClose, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useI18n } from '@/lib/i18n-context'
import { workEnvironmentLabel, workKindLabel } from '@/lib/labels'
import { Archive, ArrowUpDown } from 'lucide-react'
import type { WorkEnvironment, WorkKind } from '@/lib/api-types'
import { workEnvironments, workKinds, workTagKey } from '@/lib/domain'
import type { BrowseSearch } from './community'

type FeedSort = NonNullable<BrowseSearch['sort']>
const kinds = Object.keys(workKinds) as WorkKind[]
const environments = Object.keys(workEnvironments) as WorkEnvironment[]

function KindFilter({ value, onChange }: { value?: WorkKind; onChange: (kind?: WorkKind) => void }) {
  const { t } = useI18n()
  return (
    <ToggleGroup
      type="single"
      size="sm"
      aria-label={t('browse.kindLabel')}
      value={value ?? 'all'}
      onValueChange={(next) => {
        if (next) onChange(next === 'all' ? undefined : (next as WorkKind))
      }}
      className="flex w-full flex-wrap justify-start gap-2"
    >
      <ToggleGroupItem
        value="all"
        className="h-8 rounded-md px-2.5 text-sm text-muted-foreground sm:px-3 xl:h-7 data-[state=on]:bg-foreground data-[state=on]:text-background data-[state=on]:shadow-sm"
      >
        {t('common.all')}
      </ToggleGroupItem>
      {kinds.map((key) => (
        <ToggleGroupItem
          key={key}
          value={key}
          className="h-8 rounded-md px-2.5 text-sm text-muted-foreground sm:px-3 xl:h-7 data-[state=on]:bg-foreground data-[state=on]:text-background data-[state=on]:shadow-sm"
        >
          {workKindLabel(t, key)}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

function SortFilter({
  value,
  isSaved,
  onChange,
  fullWidth = false,
}: {
  value?: FeedSort
  isSaved: boolean
  onChange: (sort?: FeedSort) => void
  fullWidth?: boolean
}) {
  const { t } = useI18n()
  return (
    <Select
      value={value ?? 'default'}
      onValueChange={(next) =>
        onChange(next === 'latest' || next === 'popular' || next === 'featured' ? next : undefined)
      }
    >
      <SelectTrigger
        size={fullWidth ? 'default' : 'sm'}
        aria-label={t('browse.sortLabel')}
        className={fullWidth ? 'w-full' : undefined}
      >
        <ArrowUpDown aria-hidden="true" />
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          <SelectItem value="default">{isSaved ? t('browse.sort.saved') : t('browse.sort.default')}</SelectItem>
          <SelectItem value="latest">{t('browse.sort.latest')}</SelectItem>
          <SelectItem value="popular">{t('browse.sort.popular')}</SelectItem>
          {!isSaved ? <SelectItem value="featured">{t('browse.sort.featured')}</SelectItem> : null}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}

export default function FeedFilterPanel({
  search,
  isSaved,
  options,
  hasFilters,
  onChange,
  onClear,
}: {
  search: BrowseSearch
  isSaved: boolean
  options: string[]
  hasFilters: boolean
  onChange: (next: BrowseSearch) => void
  onClear: () => void
}) {
  const { t } = useI18n()
  const tags = search.tags
  return (
    <SheetContent side="bottom" className="mx-auto max-h-[88dvh] max-w-2xl gap-0 p-0">
      <SheetHeader className="border-b px-4 py-4 text-left">
        <SheetTitle>{t('browse.filtersTitle')}</SheetTitle>
        <SheetDescription className="sr-only">{t('browse.filtersDescription')}</SheetDescription>
      </SheetHeader>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <section className="grid gap-2 px-4 py-4">
          <h3 className="text-sm font-medium">{t('browse.kindLabel')}</h3>
          <KindFilter value={search.kind} onChange={(kind) => onChange({ ...search, kind })} />
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-tag-filter-heading">
          <h3 id="mobile-tag-filter-heading" className="text-sm font-medium">
            {t('browse.tagFilter')}
          </h3>
          {options.length ? (
            <ToggleGroup
              type="multiple"
              variant="outline"
              size="default"
              spacing={2}
              value={tags ?? []}
              onValueChange={(next) => onChange({ ...search, tags: next.length ? next : undefined })}
              className="flex w-full flex-wrap justify-start"
              aria-label={t('browse.tagFilter')}
            >
              {options.map((label) => {
                const key = workTagKey(label)
                return (
                  <ToggleGroupItem
                    key={key}
                    value={key}
                    className="max-w-full data-[state=on]:border-foreground/30 data-[state=on]:bg-secondary data-[state=on]:font-medium"
                  >
                    <span className="truncate">{label}</span>
                  </ToggleGroupItem>
                )
              })}
            </ToggleGroup>
          ) : (
            <p className="text-sm text-muted-foreground">{t('browse.noPublicTags')}</p>
          )}
          {tags?.length ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="justify-self-start text-muted-foreground"
              onClick={() => onChange({ ...search, tags: undefined })}
            >
              {t('browse.clearTags')}
            </Button>
          ) : null}
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-env-filter-heading">
          <h3 id="mobile-env-filter-heading" className="text-sm font-medium">
            {t('browse.envLabel')}
          </h3>
          <ToggleGroup
            type="single"
            variant="outline"
            size="default"
            spacing={2}
            value={search.env ?? 'all'}
            onValueChange={(next) => {
              if (!next) return
              onChange({ ...search, env: next === 'all' ? undefined : (next as WorkEnvironment) })
            }}
            className="flex w-full flex-wrap justify-start"
            aria-label={t('browse.envLabel')}
          >
            <ToggleGroupItem
              value="all"
              className="data-[state=on]:border-foreground/30 data-[state=on]:bg-secondary data-[state=on]:font-medium"
            >
              {t('common.all')}
            </ToggleGroupItem>
            {environments.map((key) => (
              <ToggleGroupItem
                key={key}
                value={key}
                className="data-[state=on]:border-foreground/30 data-[state=on]:bg-secondary data-[state=on]:font-medium"
              >
                {workEnvironmentLabel(t, key)}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-archived-filter-heading">
          <h3 id="mobile-archived-filter-heading" className="text-sm font-medium">
            {t('browse.archivedBadge')}
          </h3>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="w-full justify-start"
            aria-pressed={search.includeArchived === false}
            onClick={() =>
              onChange({ ...search, includeArchived: search.includeArchived === false ? undefined : false })
            }
          >
            <Archive data-icon="inline-start" aria-hidden="true" />
            {t('browse.hideArchived')}
          </Button>
          <p className="text-xs text-muted-foreground">{t('browse.hideArchivedHint')}</p>
        </section>
        <Separator />
        <section className="grid gap-2 px-4 py-4" aria-labelledby="mobile-sort-filter-heading">
          <h3 id="mobile-sort-filter-heading" className="text-sm font-medium">
            {t('browse.sortLabel')}
          </h3>
          <SortFilter
            value={search.sort}
            isSaved={isSaved}
            onChange={(sort) => onChange({ ...search, sort })}
            fullWidth
          />
        </section>
      </div>
      <SheetFooter className="flex-row items-center justify-between gap-2 border-t px-4 py-3">
        <Button type="button" variant="ghost" size="sm" onClick={onClear} disabled={!hasFilters}>
          {t('browse.clearFilters')}
        </Button>
        <SheetClose asChild>
          <Button type="button" size="sm">
            {t('browse.viewResults')}
          </Button>
        </SheetClose>
      </SheetFooter>
    </SheetContent>
  )
}
