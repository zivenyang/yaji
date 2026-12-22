import { useState, type FormEvent } from 'react'
import { FormError } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { api, toApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

export function AccountIdentitiesDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, language } = useI18n()
  const { user, refreshSession } = useAuth()
  const [error, setError] = useState<string | null>(null)
  const [pending, setPending] = useState(false)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setPending(true)
    setError(null)
    try {
      await api.updateProfile(String(new FormData(event.currentTarget).get('displayName')))
      await refreshSession()
      onOpenChange(false)
    } catch (cause) {
      setError(localizeApiErrorMessage(toApiError(cause), language))
    } finally { setPending(false) }
  }
  if (!user) return null
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent>
      <DialogHeader>
        <DialogTitle>{t('account.identities.menu')}</DialogTitle>
        <DialogDescription>{t('account.identities.description')}</DialogDescription>
      </DialogHeader>
      <p className="text-sm">{t('account.identities.author')} <strong>@{user.username}</strong></p>
      <form className="grid gap-4" onSubmit={submit}>
        <Field>
          <FieldLabel htmlFor="displayName">{t('auth.displayName')}</FieldLabel>
          <Input id="displayName" name="displayName" defaultValue={user.displayName} maxLength={40} required />
        </Field>
        {error && <FormError message={error} />}
        <Button disabled={pending}>{t('account.identities.save')}</Button>
      </form>
    </DialogContent>
  </Dialog>
}
