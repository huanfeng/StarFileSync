import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { Button } from '../components/ui/button'
import { Card } from '../components/ui/card'
import { Field } from '../components/ui/field'
import { LogoMark } from '../components/shell/Logo'
import { Input } from '../components/ui/input'

function AuthShell({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center bg-bg p-4 text-text">
      <Card className="w-full max-w-sm p-6">
        <LogoMark className="mx-auto mb-3 size-10 text-accent" />
        <h1 className="mb-4 text-center text-lg font-semibold">{title}</h1>
        {children}
      </Card>
    </div>
  )
}

export function Setup() {
  const nav = useNavigate()
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [err, setErr] = useState<string | null>(null)

  async function submit(ev: React.FormEvent) {
    ev.preventDefault()
    if (pw.length < 8) return setErr('密码至少 8 位')
    if (pw !== pw2) return setErr('两次输入的密码不一致')
    try {
      await api.setup(pw)
      nav('/', { replace: true })
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  return (
    <AuthShell title="设置管理员密码">
      <form onSubmit={submit} className="flex flex-col gap-3">
        {err && (
          <div role="alert" className="rounded-sm border border-danger/30 bg-danger-soft px-3 py-2 text-sm text-danger">
            {err}
          </div>
        )}
        <Field label="密码">
          <Input id="pw" type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} />
        </Field>
        <Field label="确认密码">
          <Input id="pw2" type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} />
        </Field>
        <Button type="submit" variant="primary" className="w-full">
          完成设置
        </Button>
      </form>
    </AuthShell>
  )
}

export function Login() {
  const nav = useNavigate()
  const [pw, setPw] = useState('')
  const [remember, setRemember] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    api.setupStatus().then((s) => s.needsSetup && nav('/setup', { replace: true })).catch(() => {})
  }, [nav])

  async function submit(ev: React.FormEvent) {
    ev.preventDefault()
    try {
      await api.login(pw, remember)
      nav('/', { replace: true })
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  return (
    <AuthShell title="登录 wind-filesync">
      <form onSubmit={submit} className="flex flex-col gap-3">
        {err && (
          <div role="alert" className="rounded-sm border border-danger/30 bg-danger-soft px-3 py-2 text-sm text-danger">
            {err}
          </div>
        )}
        {/* 隐藏的用户名字段：让浏览器/密码管理器能把密码和账号配成一对记住 */}
        <input name="username" autoComplete="username" value="admin" readOnly hidden />
        <Field label="密码">
          <Input id="pw" name="password" type="password" autoComplete="current-password" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} />
        </Field>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} />
          保持登录（30 天）
        </label>
        <p className="-mt-1 text-xs text-muted">服务重启后需重新登录</p>
        <Button type="submit" variant="primary" className="w-full">
          登录
        </Button>
      </form>
    </AuthShell>
  )
}
