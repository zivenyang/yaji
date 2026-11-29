import { useState, type FormEvent, type ReactNode } from 'react'
import { Archive, Info } from 'lucide-react'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Textarea } from '@/components/ui/textarea'
import { useI18n } from '@/lib/i18n-context'

export function PageHeading({ category, title, description, action }: { category?: string; title: string; description: string; action?: ReactNode }) {
  return <div className="flex flex-wrap items-end justify-between gap-4">
    <div className="min-w-0">
      {category ? <p className="mb-2 text-sm text-muted-foreground">{category}</p> : null}
      <h1 className="text-3xl font-semibold tracking-tight">{title}</h1>
      <p className="mt-2 max-w-3xl text-sm leading-relaxed text-muted-foreground">{description}</p>
    </div>
    {action}
  </div>
}

export function Note({ title, children, destructive = false }: { title: string; children: ReactNode; destructive?: boolean }) {
  return <Alert variant={destructive ? 'destructive' : 'default'}><Info aria-hidden="true" /><AlertTitle>{title}</AlertTitle><AlertDescription>{children}</AlertDescription></Alert>
}

export function NoResults({ title, detail }: { title:string; detail:string }) {
  return <Empty className="border"><EmptyHeader><EmptyMedia variant="icon"><Archive aria-hidden="true" /></EmptyMedia><EmptyTitle>{title}</EmptyTitle><EmptyDescription>{detail}</EmptyDescription></EmptyHeader></Empty>
}

export type Confirmation = { title:string; description:string; action:string; destructive?: boolean; commit:(reason:string)=>void }

export function ConfirmReason({ pending, onClose }: { pending: Confirmation | null; onClose: () => void }) {
  return pending ? <ReasonForm pending={pending} onClose={onClose} /> : null
}

function ReasonForm({ pending, onClose }: { pending: Confirmation; onClose: () => void }) {
  const { t } = useI18n()
  const [reason,setReason] = useState('')
  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = reason.trim()
    if (!clean) return
    pending.commit(clean)
    onClose()
  }
  return <AlertDialog open onOpenChange={open => { if (!open) onClose() }}>
    <AlertDialogContent>
      <form onSubmit={submit} className="grid gap-4">
        <AlertDialogHeader><AlertDialogTitle>{pending.title}</AlertDialogTitle><AlertDialogDescription>{pending.description}</AlertDialogDescription></AlertDialogHeader>
        <FieldGroup><Field><FieldLabel htmlFor="admin-reason">{t('common.reason')}</FieldLabel><Textarea id="admin-reason" value={reason} maxLength={400} onChange={event=>setReason(event.target.value)} required /></Field></FieldGroup>
        <AlertDialogFooter><AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel><Button type="submit" variant={pending.destructive ? 'destructive' : 'default'} disabled={!reason.trim()}>{pending.action}</Button></AlertDialogFooter>
      </form>
    </AlertDialogContent>
  </AlertDialog>
}
