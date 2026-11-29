import { useId } from 'react'
import { Badge } from '@/components/ui/badge'
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { maxWorkTags, workTagKey } from '@/lib/domain'

export function WorkTagInput({value,count,error,onChange}: {value:string;count:number;error?:string;onChange:(value:string)=>void}) {
  const id=useId()
  return <Field data-invalid={!!error}>
    <FieldLabel htmlFor={id}>作品标签（选填）</FieldLabel>
    <Input id={id} value={value} placeholder="例如：地图、可视化" maxLength={280} aria-invalid={!!error}
      aria-describedby={`${id}-hint${error?` ${id}-error`:''}`} onChange={event=>onChange(event.target.value)} />
    <FieldDescription id={`${id}-hint`}>用逗号或顿号分隔，自动合并重复标签。已填写 {count}/{maxWorkTags} 个。</FieldDescription>
    {error?<FieldError id={`${id}-error`}>{error}</FieldError>:null}
  </Field>
}

export function WorkTagBadges({tags,limit=tags.length}: {tags:readonly string[];limit?:number}) {
  if (!tags.length) return null
  return <ul aria-label="作品标签" className="flex min-w-0 flex-wrap items-center gap-1.5">
    {tags.slice(0,limit).map(tag=><li key={workTagKey(tag)} className="min-w-0 max-w-full"><Badge variant="outline" className="min-w-0 max-w-full" title={tag}><span className="truncate">{tag}</span></Badge></li>)}
    {tags.length>limit?<li><Badge variant="outline" aria-label={`另有 ${tags.length-limit} 个标签`}>+{tags.length-limit}</Badge></li>:null}
  </ul>
}
