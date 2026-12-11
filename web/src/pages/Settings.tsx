import { useQueryClient } from '@tanstack/react-query'
import { useState, useSyncExternalStore, type ReactNode } from 'react'
import { toast } from 'sonner'
import { api, ApiError } from '../api'
import { Button } from '../components/ui/button'
import { Card } from '../components/ui/card'
import { Field } from '../components/ui/field'
import { Input } from '../components/ui/input'
import { getTheme, setTheme, subscribeTheme, type Theme } from '../lib/theme'
import { qk, useInfo } from '../lib/queries'

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Card className="p-4">
      <h2 className="mb-3 text-sm font-semibold">{title}</h2>
      <div className="flex flex-col gap-3">{children}</div>
    </Card>
  )
}

/** 修改管理员密码 */
function PasswordCard() {
  const [oldPw, setOldPw] = useState('')
  const [newPw, setNewPw] = useState('')
  const [confirmPw, setConfirmPw] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const mismatch = confirmPw !== '' && newPw !== confirmPw
  const canSubmit = oldPw !== '' && newPw !== '' && confirmPw !== '' && !mismatch && !busy

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setErr(null)
    // 与初始化页一致：至少 8 位
    if (newPw.length < 8) return setErr('密码至少 8 位')
    setBusy(true)
    try {
      await api.changePassword(oldPw, newPw)
      toast.success('密码已修改，其它设备需重新登录')
      setOldPw('')
      setNewPw('')
      setConfirmPw('')
    } catch (x) {
      setErr(x instanceof ApiError && x.status === 429 ? '尝试次数过多，请稍后再试' : (x as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Section title="修改密码">
      <form onSubmit={submit} className="flex max-w-sm flex-col gap-3">
        <Field label="原密码">
          <Input type="password" autoComplete="current-password" value={oldPw} onChange={(e) => setOldPw(e.target.value)} />
        </Field>
        <Field label="新密码" hint="至少 8 位">
          <Input type="password" autoComplete="new-password" value={newPw} onChange={(e) => setNewPw(e.target.value)} />
        </Field>
        <Field label="确认新密码" error={mismatch ? '两次输入的新密码不一致' : undefined}>
          <Input type="password" autoComplete="new-password" value={confirmPw} onChange={(e) => setConfirmPw(e.target.value)} />
        </Field>
        {err && (
          <p role="alert" className="text-xs text-danger">
            {err}
          </p>
        )}
        <div>
          <Button type="submit" disabled={!canSubmit}>
            修改密码
          </Button>
        </div>
      </form>
    </Section>
  )
}

/** 节点名称 */
function NodeNameCard({ current }: { current: string | undefined }) {
  const qc = useQueryClient()
  const [name, setName] = useState(current ?? '')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setErr(null)
    const n = name.trim()
    // 与后端校验一致：1–64 字符，不含 @ : /
    if (n.length === 0) return setErr('节点名称不能为空')
    if ([...n].length > 64) return setErr('节点名称不能超过 64 个字符')
    if (/[@:/]/.test(n)) return setErr('节点名称不能包含 @ : / 字符')
    setBusy(true)
    try {
      await api.putSettings({ nodeName: n })
      toast.success('节点名称已保存')
      await qc.invalidateQueries({ queryKey: qk.info })
    } catch (x) {
      setErr((x as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Section title="节点名称">
      <form onSubmit={save} className="flex max-w-sm flex-col gap-3">
        <Field label="节点名称" hint="对已连接的备份库不生效" error={err}>
          <Input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <div>
          <Button type="submit" disabled={busy || name.trim() === ''}>
            保存
          </Button>
        </div>
      </form>
    </Section>
  )
}

const themeOptions: { value: Theme; label: string }[] = [
  { value: 'light', label: '浅色' },
  { value: 'dark', label: '深色' },
  { value: 'system', label: '跟随系统' },
]

/** 外观：选中立即生效 */
function AppearanceCard() {
  const theme = useSyncExternalStore(subscribeTheme, getTheme)
  function choose(t: Theme) {
    setTheme(t)
  }
  return (
    <Section title="外观">
      <div role="radiogroup" aria-label="主题" className="flex gap-4">
        {themeOptions.map((o) => (
          <label key={o.value} className="flex cursor-pointer items-center gap-1.5 text-sm">
            <input type="radio" name="theme" checked={theme === o.value} onChange={() => choose(o.value)} />
            {o.label}
          </label>
        ))}
      </div>
    </Section>
  )
}

/** 关于 */
function AboutCard() {
  const { data } = useInfo()
  const rows: [string, string][] = data
    ? [
        ['版本', data.version],
        ['节点名', data.nodeName],
        ['数据目录', data.dataDir],
        ['Docker', data.inDocker ? '是' : '否'],
        ['Go 版本', data.goVersion],
      ]
    : []
  return (
    <Section title="关于">
      <dl className="grid grid-cols-[6rem_1fr] gap-y-1.5 text-sm">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-muted">{k}</dt>
            <dd className="break-all">{v}</dd>
          </div>
        ))}
      </dl>
    </Section>
  )
}

/** 系统设置 */
export function Settings() {
  const { data } = useInfo()
  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-lg font-semibold">系统设置</h1>
      <PasswordCard />
      {/* info 加载后（或节点名变化后）按 key 重建，输入框取到最新值 */}
      <NodeNameCard key={data?.nodeName ?? ''} current={data?.nodeName} />
      <AppearanceCard />
      <AboutCard />
    </div>
  )
}
