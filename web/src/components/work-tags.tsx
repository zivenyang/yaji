import { useId } from 'react'
import { Badge } from '@/components/ui/badge'
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { maxWorkTags, workTagKey } from '@/lib/domain'
import { useI18n } from '@/lib/i18n-context'

export function WorkTagInput({value,count,error,onChange}: {value:string;count:number;error?:string;onChange:(value:string)=>void}) {
  const { t } = useI18n()
  const id=useId()
  return <Field data-invalid={!!error}>
    <FieldLabel htmlFor={id}>{t('tags.label')}</FieldLabel>
    <Input id={id} value={value} placeholder={t('tags.placeholder')} maxLength={280} aria-invalid={!!error}
      aria-describedby={`${id}-hint${error?` ${id}-error`:''}`} onChange={event=>onChange(event.target.value)} />
    <FieldDescription id={`${id}-hint`}>{t('tags.hint', { count, max: maxWorkTags })}</FieldDescription>
    {error?<FieldError id={`${id}-error`}>{error}</FieldError>:null}
  </Field>
}

export function WorkTagBadges({tags,limit=tags.length}: {tags:readonly string[];limit?:number}) {
  const { t } = useI18n()
  if (!tags.length) return null
  return <ul aria-label={t('tags.aria')} className="flex min-w-0 flex-wrap items-center gap-1.5">
    {tags.slice(0,limit).map(tag=><li key={workTagKey(tag)} className="min-w-0 max-w-full"><Badge variant="outline" className="min-w-0 max-w-full" title={tag}><span className="truncate">{tag}</span></Badge></li>)}
    {tags.length>limit?<li><Badge variant="outline" aria-label={t('tags.moreAria', { count: tags.length-limit })}>+{tags.length-limit}</Badge></li>:null}
  </ul>
}
