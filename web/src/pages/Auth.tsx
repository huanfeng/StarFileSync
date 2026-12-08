import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { ErrorBox, Field, inputCls, primaryBtnCls } from '../components/ui'

function AuthShell({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center bg-gray-50">
      <div className="w-80 rounded border border-gray-200 bg-white p-6">
        <h1 className="mb-4 text-lg font-semibold text-gray-900">{title}</h1>
        {children}
      </div>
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
      <form onSubmit={submit}>
        <ErrorBox message={err} />
        <Field label="密码" htmlFor="pw">
          <input id="pw" type="password" autoComplete="new-password" className={inputCls} value={pw} onChange={(e) => setPw(e.target.value)} />
        </Field>
        <Field label="确认密码" htmlFor="pw2">
          <input id="pw2" type="password" autoComplete="new-password" className={inputCls} value={pw2} onChange={(e) => setPw2(e.target.value)} />
        </Field>
        <button type="submit" className={primaryBtnCls + ' w-full'}>
          完成设置
        </button>
      </form>
    </AuthShell>
  )
}

export function Login() {
  const nav = useNavigate()
  const [pw, setPw] = useState('')
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    api.setupStatus().then((s) => s.needsSetup && nav('/setup', { replace: true })).catch(() => {})
  }, [nav])

  async function submit(ev: React.FormEvent) {
    ev.preventDefault()
    try {
      await api.login(pw)
      nav('/', { replace: true })
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  return (
    <AuthShell title="登录 wind-filesync">
      <form onSubmit={submit}>
        <ErrorBox message={err} />
        <Field label="密码" htmlFor="pw">
          <input id="pw" type="password" autoFocus className={inputCls} value={pw} onChange={(e) => setPw(e.target.value)} />
        </Field>
        <button type="submit" className={primaryBtnCls + ' w-full'}>
          登录
        </button>
      </form>
    </AuthShell>
  )
}
