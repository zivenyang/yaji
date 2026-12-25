import { useState, type FormEvent } from 'react'
import { Input } from '@/components/ui/input'
import { api, toApiError } from '@/lib/api'
import { NoResults } from "@/components/review-ui"
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

function LocalForm({ continuation }: { continuation: string }) {
  const { t } = useI18n()
  const { instance, closeLogin, refreshSession } = useAuth()
  const [register, setRegister] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    setPending(true)
    setError('')
    try {
      const { redirect } = await api.localSignIn(String(data.get('username')), String(data.get('password')), register, continuation)
      if (redirect) {
        window.location.replace(redirect)
        return
      }
      await refreshSession()
      closeLogin()
    } catch (cause) {
      setError(toApiError(cause).message)
    } finally {
      setPending(false)
    }
  }
  return <form className="grid gap-4" onSubmit={submit}>
    <label className="grid gap-2 text-sm">{t('auth.username')}
      <Input name="username" autoComplete="username" required minLength={3} maxLength={32} pattern="[a-z][a-z0-9\-]{2,31}" />
    </label>
    <label className="grid gap-2 text-sm">{t('auth.password')}
      <Input name="password" type="password" autoComplete={register ? 'new-password' : 'current-password'} required minLength={12} />
    </label>
    {register && <p className="text-sm text-muted-foreground">{t('auth.rules')}</p>}
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    <Button disabled={pending} type="submit">{t(register ? 'auth.register' : 'auth.submit')}</Button>
    {instance.registration && <Button type="button" variant="ghost" disabled={pending}
      onClick={() => { setRegister(!register); setError('') }}>{t(register ? 'auth.back' : 'auth.register')}</Button>}
  </form>
}

export function AuthDialog() {
  const { loginOpen, closeLogin, instance } = useAuth()
  const { t } = useI18n()
  const continuation = new URLSearchParams(window.location.search).get('login_continue') ?? ''
  const providers = Object.entries(instance.providers)
  if (instance.oidcEnabled) providers.unshift(['oiam', t('auth.login')])
  function start(provider: string) {
    const { pathname, search, hash } = window.location
    const params = new URLSearchParams({ provider })
    if (continuation) params.set('continue', continuation)
    else params.set('return_to', pathname + search + hash)
    window.location.assign('/api/auth/oidc/start?' + params)
  }
  return <Dialog open={loginOpen} onOpenChange={open => {
    if (!open) {
      if (continuation) window.location.replace('/')
      else closeLogin()
    }
  }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('auth.title')}</DialogTitle>
        <DialogDescription>{t(instance.localLogin || providers.length ? 'auth.description' : 'auth.unavailable')}</DialogDescription>
      </DialogHeader>
      {instance.localLogin && <LocalForm continuation={continuation} />}
      {providers.map(([id, label]) => <Button key={id} variant={instance.localLogin ? 'outline' : 'default'} onClick={() => start(id)}>{label}</Button>)}
    </DialogContent>
  </Dialog>
}

export function LoginRequired({ title, detail }: { title: string; detail: string }) {
  const { openLogin, status } = useAuth()
  const { t } = useI18n()
  return <div className="grid gap-3">
    <NoResults title={title} detail={detail} />
    {status === 'ready' ? <Button type="button" className="justify-self-start" onClick={openLogin}>{t('common.login')}</Button> : null}
  </div>
}
