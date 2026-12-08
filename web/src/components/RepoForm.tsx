import { useState } from 'react'
import type { Endpoint, RepoInput } from '../api'
import { btnCls, ErrorBox, Field, inputCls, primaryBtnCls } from './ui'

export function RepoForm({
  endpoints,
  onSubmit,
  onCancel,
  error,
  busy,
}: {
  endpoints: Endpoint[]
  onSubmit: (r: RepoInput) => void
  onCancel: () => void
  error?: string | null
  busy?: boolean
}) {
  const [mode, setMode] = useState<'create' | 'connect'>('create')
  const [name, setName] = useState('')
  const [endpointId, setEndpointId] = useState(endpoints[0]?.id ?? '')
  const [subPath, setSubPath] = useState('')
  const [password, setPassword] = useState('')
  const [confirmed, setConfirmed] = useState(false)

  const creating = mode === 'create'
  const canSubmit = !busy && endpointId !== '' && (!creating || confirmed)

  function submit(ev: React.FormEvent) {
    ev.preventDefault()
    if (!canSubmit) return
    onSubmit({ name: name.trim(), endpointId, subPath: subPath.trim(), password, mode })
  }

  return (
    <form onSubmit={submit} className="max-w-xl rounded border border-gray-200 bg-white p-4">
      <ErrorBox message={error ?? null} />
      <div className="mb-3 flex gap-4 text-sm">
        <label className="flex items-center gap-1">
          <input type="radio" name="repo-mode" checked={creating} onChange={() => setMode('create')} />
          新建
        </label>
        <label className="flex items-center gap-1">
          <input type="radio" name="repo-mode" checked={!creating} onChange={() => setMode('connect')} />
          连接已有
        </label>
      </div>
      <Field label="名称" htmlFor="repo-name">
        <input id="repo-name" required className={inputCls} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="端点" htmlFor="repo-ep">
        <select id="repo-ep" className={inputCls} value={endpointId} onChange={(e) => setEndpointId(e.target.value)}>
          {endpoints.length === 0 && <option value="">（请先创建端点）</option>}
          {endpoints.map((e) => (
            <option key={e.id} value={e.id}>
              {e.name}
            </option>
          ))}
        </select>
      </Field>
      <Field label="子路径" htmlFor="repo-sub" hint="仓库在端点下的子目录，可留空">
        <input id="repo-sub" className={inputCls} value={subPath} onChange={(e) => setSubPath(e.target.value)} />
      </Field>
      <Field label="仓库密码" htmlFor="repo-pw">
        <input
          id="repo-pw"
          type="password"
          required
          autoComplete="new-password"
          className={inputCls}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </Field>
      {creating && (
        <div className="mb-3 rounded border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">
          <p className="mb-2 font-semibold">仓库密码丢失将无法恢复数据</p>
          <label className="flex items-start gap-2">
            <input type="checkbox" className="mt-1" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />
            <span>我已妥善保管仓库密码</span>
          </label>
        </div>
      )}
      <div className="flex gap-2">
        <button type="submit" className={primaryBtnCls} disabled={!canSubmit}>
          {creating ? '创建仓库' : '连接仓库'}
        </button>
        <button type="button" className={btnCls} onClick={onCancel}>
          取消
        </button>
      </div>
    </form>
  )
}
