import { useCallback, useEffect, useState } from 'react'
import { api, type NotifyChannel, type NotifyChannelInput } from '../api'
import { btnCls, dangerBtnCls, ErrorBox, Field, inputCls, PageHeader, primaryBtnCls } from '../components/ui'

const modeLabel: Record<NotifyChannel['mode'], string> = { every: '每次', throttle: '限频', digest: '每日汇总' }
const kindLabel: Record<NotifyChannel['kind'], string> = { feishu: '飞书', webhook: 'Webhook' }

function ChannelForm({
  initial,
  onSubmit,
  onCancel,
  error,
}: {
  initial?: NotifyChannel
  onSubmit: (c: NotifyChannelInput) => void
  onCancel: () => void
  error: string | null
}) {
  const [name, setName] = useState(initial?.name ?? '')
  const [kind, setKind] = useState<NotifyChannel['kind']>(initial?.kind ?? 'feishu')
  const [url, setUrl] = useState(initial?.url ?? '')
  const [secret, setSecret] = useState(initial?.secret ?? '')
  const [mode, setMode] = useState<NotifyChannel['mode']>(initial?.mode ?? 'every')
  const [throttle, setThrottle] = useState(initial?.throttleMinutes ?? 60)
  const [digestAt, setDigestAt] = useState(initial?.digestAt ?? '')
  const [recovery, setRecovery] = useState(initial?.notifyRecovery ?? false)
  const [enabled, setEnabled] = useState(initial?.enabled ?? true)

  function submit(ev: React.FormEvent) {
    ev.preventDefault()
    onSubmit({
      name: name.trim(),
      kind,
      url: url.trim(),
      secret: kind === 'feishu' ? secret : '',
      mode,
      throttleMinutes: mode === 'throttle' ? throttle : 0,
      digestAt: mode === 'digest' ? digestAt : '',
      notifyRecovery: recovery,
      enabled,
    })
  }

  return (
    <form onSubmit={submit} className="max-w-xl rounded border border-gray-200 bg-white p-4">
      <ErrorBox message={error} />
      <Field label="名称" htmlFor="nc-name">
        <input id="nc-name" required className={inputCls} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="类型" htmlFor="nc-kind">
        <select id="nc-kind" className={inputCls} value={kind} onChange={(e) => setKind(e.target.value as NotifyChannel['kind'])}>
          <option value="feishu">飞书</option>
          <option value="webhook">Webhook</option>
        </select>
      </Field>
      <Field label="URL" htmlFor="nc-url">
        <input id="nc-url" required className={inputCls} value={url} onChange={(e) => setUrl(e.target.value)} />
      </Field>
      {kind === 'feishu' && (
        <Field label="签名密钥" htmlFor="nc-secret" hint="可选；未修改时保持原值">
          <input id="nc-secret" type="password" className={inputCls} value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
      )}
      <Field label="通知方式" htmlFor="nc-mode">
        <select id="nc-mode" className={inputCls} value={mode} onChange={(e) => setMode(e.target.value as NotifyChannel['mode'])}>
          <option value="every">每次失败都通知</option>
          <option value="throttle">限频（同一任务每 N 分钟最多一次）</option>
          <option value="digest">每日汇总</option>
        </select>
      </Field>
      {mode === 'throttle' && (
        <Field label="节流分钟" htmlFor="nc-throttle">
          <input id="nc-throttle" type="number" min={0} className={inputCls} value={throttle} onChange={(e) => setThrottle(Number(e.target.value))} />
        </Field>
      )}
      {mode === 'digest' && (
        <Field label="汇总时间" htmlFor="nc-digest" hint="格式 HH:MM，例如 08:30">
          <input id="nc-digest" required className={inputCls} value={digestAt} onChange={(e) => setDigestAt(e.target.value)} />
        </Field>
      )}
      <label className="mb-2 flex items-center gap-2 text-sm">
        <input type="checkbox" checked={recovery} onChange={(e) => setRecovery(e.target.checked)} />
        失败后恢复时也通知
      </label>
      <label className="mb-4 flex items-center gap-2 text-sm">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        启用
      </label>
      <div className="flex gap-2">
        <button type="submit" className={primaryBtnCls}>
          保存
        </button>
        <button type="button" className={btnCls} onClick={onCancel}>
          取消
        </button>
      </div>
    </form>
  )
}

export function Notify() {
  const [list, setList] = useState<NotifyChannel[]>([])
  const [editing, setEditing] = useState<NotifyChannel | 'new' | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [msg, setMsg] = useState<Record<string, string>>({})

  const load = useCallback(() => {
    api.listNotifyChannels().then(setList).catch((e) => setErr(e.message))
  }, [])
  useEffect(load, [load])

  async function save(input: NotifyChannelInput) {
    setErr(null)
    try {
      if (editing === 'new') await api.createNotifyChannel(input)
      else if (editing) await api.updateNotifyChannel(editing.id, input)
      setEditing(null)
      load()
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  async function remove(c: NotifyChannel) {
    if (!confirm(`删除通知渠道「${c.name}」？`)) return
    try {
      await api.deleteNotifyChannel(c.id)
      load()
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  async function test(c: NotifyChannel) {
    setMsg((m) => ({ ...m, [c.id]: '发送中…' }))
    try {
      const r = await api.testNotifyChannel(c.id)
      setMsg((m) => ({ ...m, [c.id]: r.ok ? '测试通知已发送' : `发送失败：${r.error}` }))
    } catch (e) {
      setMsg((m) => ({ ...m, [c.id]: `发送失败：${(e as Error).message}` }))
    }
  }

  if (editing) {
    return (
      <>
        <PageHeader title={editing === 'new' ? '新建通知渠道' : '编辑通知渠道'} />
        <ChannelForm
          key={editing === 'new' ? 'new' : editing.id}
          initial={editing === 'new' ? undefined : editing}
          onSubmit={save}
          onCancel={() => {
            setEditing(null)
            setErr(null)
          }}
          error={err}
        />
      </>
    )
  }
  return (
    <>
      <PageHeader
        title="通知"
        action={
          <button className={primaryBtnCls} onClick={() => setEditing('new')}>
            新建渠道
          </button>
        }
      />
      <ErrorBox message={err} />
      {list.length === 0 ? (
        <p className="text-sm text-gray-500">还没有通知渠道</p>
      ) : (
        <table className="w-full rounded border border-gray-200 bg-white text-sm">
          <thead className="bg-gray-50 text-left text-gray-600">
            <tr>
              <th className="p-2">名称</th>
              <th className="p-2">类型</th>
              <th className="p-2">方式</th>
              <th className="p-2">操作</th>
            </tr>
          </thead>
          <tbody>
            {list.map((c) => (
              <tr key={c.id} className="border-t border-gray-100">
                <td className="p-2">
                  {c.name}
                  {!c.enabled && <span className="ml-1 text-xs text-gray-400">（已停用）</span>}
                </td>
                <td className="p-2">{kindLabel[c.kind]}</td>
                <td className="p-2">{modeLabel[c.mode]}</td>
                <td className="p-2">
                  <div className="flex items-center gap-2">
                    <button className={btnCls} onClick={() => test(c)}>
                      发送测试
                    </button>
                    <button className={btnCls} onClick={() => setEditing(c)}>
                      编辑
                    </button>
                    <button className={dangerBtnCls} onClick={() => remove(c)}>
                      删除
                    </button>
                    {msg[c.id] && <span className="text-xs text-gray-600">{msg[c.id]}</span>}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  )
}
