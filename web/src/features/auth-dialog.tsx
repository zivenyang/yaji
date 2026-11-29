import { useState, type FormEvent } from 'react'
import { FormError } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toApiError } from '@/lib/api'
import { useAuth } from '@/lib/auth'

const usernamePattern = /^[a-zA-Z0-9_.-]{3,32}$/

export function AuthDialog() {
  const { loginOpen, closeLogin, instance } = useAuth()
  return <Dialog open={loginOpen} onOpenChange={open => { if (!open) closeLogin() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>登录雅集</DialogTitle>
        <DialogDescription>使用本实例的真实账号。登录状态由服务端会话 Cookie 维护，不提供演示身份切换。</DialogDescription>
      </DialogHeader>
      <Tabs defaultValue="login">
        <TabsList aria-label="登录或注册" className="w-full">
          <TabsTrigger value="login">登录</TabsTrigger>
          <TabsTrigger value="register" disabled={!instance.registrationEnabled}>注册</TabsTrigger>
        </TabsList>
        <TabsContent value="login" className="pt-2"><LoginForm onDone={closeLogin} /></TabsContent>
        <TabsContent value="register" className="pt-2">
          {instance.registrationEnabled
            ? <RegisterForm onDone={closeLogin} />
            : <p role="status" className="text-sm text-muted-foreground">本实例已关闭自助注册，请联系管理员开通账号。</p>}
        </TabsContent>
      </Tabs>
    </DialogContent>
  </Dialog>
}

function LoginForm({ onDone }: { onDone: () => void }) {
  const { login } = useAuth()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    const username = String(data.get('username') ?? '').trim()
    const password = String(data.get('password') ?? '')
    if (!username || !password) { setError('请填写用户名和密码。'); return }
    setPending(true)
    setError(null)
    try {
      await login(username, password)
      onDone()
    } catch (cause) {
      setError(toApiError(cause).message)
    } finally {
      setPending(false)
    }
  }
  return <form onSubmit={submit} className="grid gap-4" noValidate>
    <FieldGroup>
      <Field><FieldLabel htmlFor="login-username">用户名</FieldLabel><Input id="login-username" name="username" autoComplete="username" maxLength={32} required /></Field>
      <Field><FieldLabel htmlFor="login-password">密码</FieldLabel><Input id="login-password" name="password" type="password" autoComplete="current-password" maxLength={200} required /></Field>
    </FieldGroup>
    <FormError message={error} />
    <Button type="submit" disabled={pending}>{pending ? '正在登录…' : '登录'}</Button>
  </form>
}

function RegisterForm({ onDone }: { onDone: () => void }) {
  const { register } = useAuth()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending) return
    const data = new FormData(event.currentTarget)
    const username = String(data.get('username') ?? '').trim()
    const displayName = String(data.get('displayName') ?? '').trim()
    const password = String(data.get('password') ?? '')
    if (!usernamePattern.test(username)) { setError('用户名需为 3–32 位字母、数字、下划线、点或连字符。'); return }
    if (!displayName || displayName.length > 40) { setError('显示名需为 1–40 个字符。'); return }
    if (password.length < 10 || password.length > 200) { setError('密码长度需为 10–200 个字符。'); return }
    setPending(true)
    setError(null)
    try {
      await register({ username, displayName, password })
      onDone()
    } catch (cause) {
      setError(toApiError(cause).message)
    } finally {
      setPending(false)
    }
  }
  return <form onSubmit={submit} className="grid gap-4" noValidate>
    <FieldGroup>
      <Field><FieldLabel htmlFor="register-username">用户名</FieldLabel><Input id="register-username" name="username" autoComplete="username" maxLength={32} required /><FieldDescription>3–32 位字母、数字、下划线、点或连字符，用于登录。</FieldDescription></Field>
      <Field><FieldLabel htmlFor="register-display">显示名</FieldLabel><Input id="register-display" name="displayName" autoComplete="nickname" maxLength={40} required /></Field>
      <Field><FieldLabel htmlFor="register-password">密码</FieldLabel><Input id="register-password" name="password" type="password" autoComplete="new-password" minLength={10} maxLength={200} required /><FieldDescription>至少 10 个字符。服务端只保存哈希。</FieldDescription></Field>
    </FieldGroup>
    <FormError message={error} />
    <Button type="submit" disabled={pending}>{pending ? '正在创建…' : '注册并登录'}</Button>
  </form>
}

export function LoginRequired({ title, detail }: { title: string; detail: string }) {
  const { openLogin, status } = useAuth()
  return <div className="grid gap-3">
    <NoResults title={title} detail={detail} />
    {status === 'ready' ? <Button type="button" className="justify-self-start" onClick={openLogin}>登录</Button> : null}
  </div>
}
