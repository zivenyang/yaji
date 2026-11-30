import { useEffect, useState, type FormEvent } from 'react'
import { FormError } from '@/components/async-state'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { api, toApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import type { Identity } from '@/lib/api-types'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

/**
 * 账号与绑定：最小界面，只做两件事——展示当前账号的本地/目录身份，
 * 以及让已登录的本地账号显式验证并绑定一个目录账号。
 * 绑定不会创建新账号，也不会合并同名/同邮箱账号。
 */
export function AccountIdentitiesDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, language } = useI18n()
  const { user } = useAuth()
  const [identities, setIdentities] = useState<Identity[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [pending, setPending] = useState(false)

  useEffect(() => {
    if (!open || !user) return
    let cancelled = false
    setIdentities(null)
    setError(null)
    setNotice(null)
    api.identities()
      .then(items => { if (!cancelled) setIdentities(items) })
      .catch(cause => { if (!cancelled) setError(localizeApiErrorMessage(toApiError(cause), language)) })
    return () => { cancelled = true }
  }, [open, user, language])

  const ldap = identities?.find(item => item.provider === 'ldap')
  const canBind = Boolean(ldap?.available && ldap.status === 'not_bound')

  async function bind(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    const username = String(data.get('ldapUsername') ?? '').trim()
    const password = String(data.get('ldapPassword') ?? '')
    if (!username || !password) { setError(t('account.identities.validation')); return }
    setPending(true)
    setError(null)
    setNotice(null)
    try {
      const next = await api.bindLDAPIdentity(username, password)
      setIdentities(next)
      setNotice(t('account.identities.success'))
      event.currentTarget.reset()
    } catch (cause) {
      setError(localizeApiErrorMessage(toApiError(cause), language))
    } finally {
      setPending(false)
    }
  }

  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('account.identities.title')}</DialogTitle>
        <DialogDescription>{t('account.identities.description')}</DialogDescription>
      </DialogHeader>
      {error ? <FormError message={error} /> : null}
      {notice ? <p role="status" className="text-sm text-muted-foreground">{notice}</p> : null}
      {identities === null ? <p className="text-sm text-muted-foreground">{t('account.identities.loading')}</p> : <ul className="grid gap-2">
        {identities.map(item => <li key={`${item.provider}-${item.directory ?? ''}-${item.status}`} className="rounded-lg border p-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <strong>{t(item.provider === 'ldap' ? 'account.identities.ldap' : item.provider === 'local' ? 'account.identities.local' : 'account.identities.oidc')}</strong>
            <span className="text-xs text-muted-foreground">{item.status}</span>
          </div>
          <p className="mt-1 text-muted-foreground wrap-break-word">{item.description}</p>
          {item.username ? <p className="text-xs text-muted-foreground">{t('account.identities.directoryUser', { name: item.username })}</p> : null}
        </li>)}
      </ul>}
      {canBind ? <form onSubmit={bind} className="grid gap-4 border-t pt-4" noValidate>
        <div>
          <h3 className="text-sm font-medium">{t('account.identities.bindTitle')}</h3>
          <p className="text-sm text-muted-foreground">{t('account.identities.bindDescription')}</p>
        </div>
        <FieldGroup>
          <Field><FieldLabel htmlFor="bind-ldap-username">{t('auth.username')}</FieldLabel><Input id="bind-ldap-username" name="ldapUsername" autoComplete="username" maxLength={64} required /></Field>
          <Field><FieldLabel htmlFor="bind-ldap-password">{t('auth.password')}</FieldLabel><Input id="bind-ldap-password" name="ldapPassword" type="password" autoComplete="current-password" maxLength={200} required /><FieldDescription>{t('account.identities.bindHint')}</FieldDescription></Field>
        </FieldGroup>
        <Button type="submit" disabled={pending}>{pending ? t('account.identities.bindPending') : t('account.identities.bindSubmit')}</Button>
      </form> : null}
      {ldap && !ldap.available ? <p className="text-sm text-muted-foreground">{t('account.identities.unavailable')}</p> : null}
      {identities?.some(item => item.provider === 'oidc' && !item.available) ? <p className="text-xs text-muted-foreground">{t('account.identities.oidcNote')}</p> : null}
    </DialogContent>
  </Dialog>
}
