import { useState, type FormEvent } from 'react'
import { FormError } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toApiError } from '@/lib/api'
import { localizeApiErrorMessage } from '@/lib/api-errors'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

const usernamePattern = /^[a-zA-Z0-9_.-]{3,32}$/

export function AuthDialog() {
  const { loginOpen, closeLogin, instance } = useAuth()
  const { t } = useI18n()
  return <Dialog open={loginOpen} onOpenChange={open => { if (!open) closeLogin() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('auth.title')}</DialogTitle>
        <DialogDescription>{t('auth.description')}</DialogDescription>
      </DialogHeader>
      <Tabs defaultValue="login">
        <TabsList aria-label={t('auth.tabsLabel')} className="w-full">
          <TabsTrigger value="login">{t('auth.login')}</TabsTrigger>
          <TabsTrigger value="register" disabled={!instance.registrationEnabled}>{t('auth.register')}</TabsTrigger>
        </TabsList>
        <TabsContent value="login" className="pt-2"><LoginForm onDone={closeLogin} /></TabsContent>
        <TabsContent value="register" className="pt-2">
          {instance.registrationEnabled
            ? <RegisterForm onDone={closeLogin} />
            : <p role="status" className="text-sm text-muted-foreground">{t('auth.registrationClosed')}</p>}
        </TabsContent>
      </Tabs>
    </DialogContent>
  </Dialog>
}

function LoginForm({ onDone }: { onDone: () => void }) {
  const { login, ldapLogin, instance } = useAuth()
  const { t, language } = useI18n()
  const [pending, setPending] = useState(false)
  const [ldapMode, setLdapMode] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    const username = String(data.get('username') ?? '').trim()
    const password = String(data.get('password') ?? '')
    if (!username || !password) { setError(t('auth.validation.credentials')); return }
    setPending(true)
    setError(null)
    try {
      if (ldapMode) await ldapLogin(username, password)
      else await login(username, password)
      onDone()
    } catch (cause) {
      setError(localizeApiErrorMessage(toApiError(cause), language))
    } finally {
      setPending(false)
    }
  }
  return <form onSubmit={submit} className="grid gap-4" noValidate>
    <FieldGroup>
      <Field><FieldLabel htmlFor="login-username">{t('auth.username')}</FieldLabel><Input id="login-username" name="username" autoComplete="username" maxLength={64} required /></Field>
      <Field><FieldLabel htmlFor="login-password">{t('auth.password')}</FieldLabel><Input id="login-password" name="password" type="password" autoComplete="current-password" maxLength={200} required /></Field>
      {instance.ldapEnabled ? <Field>
        <label className="flex items-center gap-2 text-sm"><input type="checkbox" className="size-4" checked={ldapMode} onChange={event => setLdapMode(event.currentTarget.checked)} />{t('auth.ldapToggle')}</label>
        <FieldDescription>{t('auth.ldapHint')}</FieldDescription>
      </Field> : null}
    </FieldGroup>
    <FormError message={error} />
    <Button type="submit" disabled={pending}>{pending ? t('auth.loginPending') : (ldapMode ? t('auth.ldapLogin') : t('auth.login'))}</Button>
  </form>
}

function RegisterForm({ onDone }: { onDone: () => void }) {
  const { register } = useAuth()
  const { t, language } = useI18n()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    const username = String(data.get('username') ?? '').trim()
    const displayName = String(data.get('displayName') ?? '').trim()
    const password = String(data.get('password') ?? '')
    if (!usernamePattern.test(username)) { setError(t('auth.validation.username')); return }
    if (!displayName || displayName.length > 40) { setError(t('auth.validation.displayName')); return }
    if (password.length < 10 || password.length > 200) { setError(t('auth.validation.password')); return }
    setPending(true)
    setError(null)
    try {
      await register({ username, displayName, password })
      onDone()
    } catch (cause) {
      setError(localizeApiErrorMessage(toApiError(cause), language))
    } finally {
      setPending(false)
    }
  }
  return <form onSubmit={submit} className="grid gap-4" noValidate>
    <FieldGroup>
      <Field><FieldLabel htmlFor="register-username">{t('auth.username')}</FieldLabel><Input id="register-username" name="username" autoComplete="username" maxLength={32} required /><FieldDescription>{t('auth.usernameHint')}</FieldDescription></Field>
      <Field><FieldLabel htmlFor="register-display">{t('auth.displayName')}</FieldLabel><Input id="register-display" name="displayName" autoComplete="nickname" maxLength={40} required /></Field>
      <Field><FieldLabel htmlFor="register-password">{t('auth.password')}</FieldLabel><Input id="register-password" name="password" type="password" autoComplete="new-password" minLength={10} maxLength={200} required /><FieldDescription>{t('auth.passwordHint')}</FieldDescription></Field>
    </FieldGroup>
    <FormError message={error} />
    <Button type="submit" disabled={pending}>{pending ? t('auth.registerPending') : t('auth.registerAndLogin')}</Button>
  </form>
}

export function LoginRequired({ title, detail }: { title: string; detail: string }) {
  const { openLogin, status } = useAuth()
  const { t } = useI18n()
  return <div className="grid gap-3">
    <NoResults title={title} detail={detail} />
    {status === 'ready' ? <Button type="button" className="justify-self-start" onClick={openLogin}>{t('common.login')}</Button> : null}
  </div>
}
