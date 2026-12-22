import { NoResults } from "@/components/review-ui"
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'

export function AuthDialog() {
  const { loginOpen, closeLogin, instance } = useAuth()
  const { t } = useI18n()
  return <Dialog open={loginOpen} onOpenChange={open => { if (!open) closeLogin() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('auth.title')}</DialogTitle>
        <DialogDescription>{t('auth.description')}</DialogDescription>
      </DialogHeader>
      <Button disabled={!instance.oidcEnabled} onClick={() => {
        const {pathname, search, hash} = window.location
        window.location.assign('/api/auth/oidc/start?' + new URLSearchParams({return_to: pathname + search + hash}))
      }}>{t(instance.oidcEnabled ? 'auth.login' : 'auth.unavailable')}</Button>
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
