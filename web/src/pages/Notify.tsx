import { useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Send, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { toast } from 'sonner'
import { api, type NotifyChannel, type NotifyChannelInput } from '../api'
import { SelectField } from '../components/SelectField'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Card } from '../components/ui/card'
import { useConfirm } from '../components/ui/confirm'
import { Field } from '../components/ui/field'
import { Input } from '../components/ui/input'
import { Label } from '../components/ui/label'
import { SelectItem } from '../components/ui/select'
import { Switch } from '../components/ui/switch'
import { qk, useNotifyChannels } from '../lib/queries'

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

  function submit(ev: FormEvent) {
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
    <Card className="max-w-xl p-4">
      <form onSubmit={submit} className="flex flex-col gap-3">
        {error && (
          <div role="alert" className="rounded-sm bg-danger-soft px-3 py-2 text-sm text-danger">
            {error}
          </div>
        )}
        <Field label="名称">
          <Input required value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <SelectField label="类型" value={kind} onValueChange={(v) => setKind(v as NotifyChannel['kind'])}>
          <SelectItem value="feishu">飞书</SelectItem>
          <SelectItem value="webhook">Webhook</SelectItem>
        </SelectField>
        <Field label="URL">
          <Input required value={url} onChange={(e) => setUrl(e.target.value)} />
        </Field>
        {kind === 'feishu' && (
          <Field label="签名密钥" hint="可选；未修改时保持原值">
            <Input type="password" value={secret} onChange={(e) => setSecret(e.target.value)} />
          </Field>
        )}
        <SelectField label="通知方式" value={mode} onValueChange={(v) => setMode(v as NotifyChannel['mode'])}>
          <SelectItem value="every">每次失败都通知</SelectItem>
          <SelectItem value="throttle">限频（同一任务每 N 分钟最多一次）</SelectItem>
          <SelectItem value="digest">每日汇总</SelectItem>
        </SelectField>
        {mode === 'throttle' && (
          <Field label="限频间隔（分钟）">
            <Input type="number" min={0} value={throttle} onChange={(e) => setThrottle(Number(e.target.value))} />
          </Field>
        )}
        {mode === 'digest' && (
          <Field label="汇总时间" hint="格式 HH:MM，例如 08:30">
            <Input required value={digestAt} onChange={(e) => setDigestAt(e.target.value)} />
          </Field>
        )}
        <div className="flex items-center gap-2">
          <Switch id="nc-recovery" checked={recovery} onCheckedChange={setRecovery} />
          <Label htmlFor="nc-recovery">失败后恢复时也通知</Label>
        </div>
        <div className="flex items-center gap-2">
          <Switch id="nc-enabled" checked={enabled} onCheckedChange={setEnabled} />
          <Label htmlFor="nc-enabled">启用</Label>
        </div>
        <div className="flex gap-2">
          <Button type="submit" variant="primary">
            保存
          </Button>
          <Button onClick={onCancel}>取消</Button>
        </div>
      </form>
    </Card>
  )
}

export function Notify() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const channels = useNotifyChannels()
  const [editing, setEditing] = useState<NotifyChannel | 'new' | null>(null)
  const [formErr, setFormErr] = useState<string | null>(null)

  const refresh = () => qc.invalidateQueries({ queryKey: qk.notifyChannels })

  async function save(input: NotifyChannelInput) {
    setFormErr(null)
    try {
      if (editing === 'new') await api.createNotifyChannel(input)
      else if (editing) await api.updateNotifyChannel(editing.id, input)
      setEditing(null)
      toast.success('已保存通知渠道')
      await refresh()
    } catch (e) {
      setFormErr((e as Error).message)
    }
  }
  async function remove(c: NotifyChannel) {
    const ok = await confirm({
      title: `删除通知渠道「${c.name}」？`,
      confirmText: '删除',
      danger: true,
    })
    if (!ok) return
    try {
      await api.deleteNotifyChannel(c.id)
      toast.success(`已删除「${c.name}」`)
      await refresh()
    } catch (e) {
      toast.error(`无法删除「${c.name}」：${(e as Error).message}`)
    }
  }
  async function test(c: NotifyChannel) {
    const id = toast.loading(`正在向「${c.name}」发送测试通知…`)
    try {
      const r = await api.testNotifyChannel(c.id)
      if (r.ok) toast.success('测试通知已发送', { id })
      else toast.error(`发送失败：${r.error}`, { id })
    } catch (e) {
      toast.error(`发送失败：${(e as Error).message}`, { id })
    }
  }

  if (editing) {
    return (
      <div className="flex flex-col gap-3">
        <h2 className="text-base font-semibold">{editing === 'new' ? '新建通知渠道' : '编辑通知渠道'}</h2>
        <ChannelForm
          key={editing === 'new' ? 'new' : editing.id}
          initial={editing === 'new' ? undefined : editing}
          onSubmit={save}
          onCancel={() => {
            setEditing(null)
            setFormErr(null)
          }}
          error={formErr}
        />
      </div>
    )
  }

  const list = channels.data ?? []
  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted">任务失败时通过飞书或 Webhook 发送通知。</p>
        <Button variant="primary" onClick={() => setEditing('new')}>
          <Plus className="size-4" />
          新建渠道
        </Button>
      </div>
      {channels.error && (
        <div role="alert" className="rounded-sm bg-danger-soft px-3 py-2 text-sm text-danger">
          加载失败：{channels.error.message}
        </div>
      )}
      {channels.isPending ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : list.length === 0 ? (
        <Card className="p-8 text-center text-sm text-muted">暂无通知渠道</Card>
      ) : (
        <Card className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="border-b border-border text-left text-xs text-muted">
              <tr>
                <th className="px-3 py-2 font-medium">名称</th>
                <th className="px-3 py-2 font-medium">类型</th>
                <th className="px-3 py-2 font-medium">方式</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((c) => (
                <tr key={c.id} className="border-b border-border last:border-0 hover:bg-surface-hover">
                  <td className="px-3 py-2">
                    <span className="font-medium">{c.name}</span>
                    {!c.enabled && <Badge className="ml-2">已停用</Badge>}
                  </td>
                  <td className="px-3 py-2">{kindLabel[c.kind]}</td>
                  <td className="px-3 py-2">{modeLabel[c.mode]}</td>
                  <td className="px-3 py-2">
                    <div className="flex justify-end gap-2">
                      <Button size="sm" onClick={() => test(c)}>
                        <Send className="size-3.5" />
                        发送测试
                      </Button>
                      <Button size="sm" onClick={() => setEditing(c)}>
                        <Pencil className="size-3.5" />
                        编辑
                      </Button>
                      <Button size="sm" onClick={() => remove(c)}>
                        <Trash2 className="size-3.5" />
                        删除
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}
    </div>
  )
}
