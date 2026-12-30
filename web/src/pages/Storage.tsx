import { useQueryClient } from '@tanstack/react-query'
import { Pencil, Plug, Plus, Trash2, X } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Badge, Button, Card, TopBar, TruncateText, useConfirm } from '@star/ui'
import { api, type Endpoint, type Repo, type Task } from '../api'
import { EndpointDialog } from '../components/EndpointDialog'
import { kindLabels } from '../lib/endpointKinds'
import { qk, useEndpoints, useRepos, useTasks } from '../lib/queries'

/** 位置摘要：一眼看出连到哪里 */
function locationSummary(e: Endpoint): string {
  const p = e.path.replace(/^\/+/, '')
  switch (e.kind) {
    case 'local':
      return e.path
    case 'smb':
      return `smb://${e.params.host ?? ''}/${p}`
    case 'sftp':
      return `sftp://${e.params.user ?? ''}@${e.params.host ?? ''}${e.params.port ? `:${e.params.port}` : ''}/${p}`
    case 'webdav':
      return `${(e.params.url ?? '').replace(/\/+$/, '')}/${p}`
    case 's3':
      return `${e.params.endpoint || e.params.provider || 's3'} · ${p}`
  }
}

interface Usage {
  tasks: { id: string; name: string }[]
  repos: { id: string; name: string }[]
}

function usageOf(e: Endpoint, tasks: Task[], repos: Repo[]): Usage {
  return {
    tasks: tasks
      .filter((t) => t.sourceEndpointId === e.id || t.mirrorTargets.some((m) => m.endpointId === e.id))
      .map((t) => ({ id: t.id, name: t.name })),
    repos: repos.filter((r) => r.endpointId === e.id).map((r) => ({ id: r.id, name: r.name })),
  }
}

export function Storage() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const endpoints = useEndpoints()
  const tasks = useTasks()
  const repos = useRepos()
  const [dialog, setDialog] = useState<{ endpoint?: Endpoint } | null>(null)
  const [error, setError] = useState<string | null>(null)

  async function remove(e: Endpoint) {
    const ok = await ask({
      title: `删除存储位置「${e.name}」？`,
      body: '只删除本机的登记信息，不会删除存储位置上的文件。',
      confirmLabel: '删除',
      danger: true,
    })
    if (!ok) return
    setError(null)
    try {
      await api.deleteEndpoint(e.id)
      toast.success(`已删除「${e.name}」`)
      await qc.invalidateQueries({ queryKey: qk.endpoints })
    } catch (x) {
      // 409：仍被任务或备份库使用，后端会说明原因
      setError(`无法删除「${e.name}」：${(x as Error).message}`)
    }
  }

  async function probe(e: Endpoint) {
    const id = toast.loading(`正在测试「${e.name}」…`)
    try {
      const r = await api.probeEndpoint(e.id)
      if (r.ok) toast.success(r.note ? `连接正常。${r.note}` : '连接正常', { id })
      else toast.error(`连接失败：${r.error}`, { id })
    } catch (x) {
      toast.error(`连接失败：${(x as Error).message}`, { id })
    }
  }

  const list = endpoints.data ?? []
  const loadError = endpoints.error ?? tasks.error ?? repos.error

  return (
    <div className="flex flex-col gap-4">
      <TopBar title="存储位置" />
      {confirmNode}
      <div className="flex items-center justify-between gap-x-4 gap-y-3 max-sm:flex-col max-sm:items-start">
        <p className="text-sm text-muted">存储位置承载备份库与镜像目标，可被多个任务共用。</p>
        <Button variant="primary" onClick={() => setDialog({})}>
          <Plus className="size-4" />
          新建存储位置
        </Button>
      </div>

      {(error || loadError) && (
        <div role="alert" className="flex items-start gap-2 rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
          <span className="flex-1">{error ?? `加载失败：${loadError?.message}`}</span>
          {error && (
            <button type="button" aria-label="关闭提示" onClick={() => setError(null)}>
              <X className="size-4" />
            </button>
          )}
        </div>
      )}

      {endpoints.isPending ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : list.length === 0 ? (
        <Card className="flex flex-col items-center gap-3 p-8 text-center">
          <p className="text-sm text-muted">暂无存储位置</p>
          <Button variant="primary" onClick={() => setDialog({})}>
            <Plus className="size-4" />
            新建存储位置
          </Button>
        </Card>
      ) : (
        <Card className="overflow-x-auto">
          <table className="w-full whitespace-nowrap text-sm">
            <thead className="border-b border-border text-left text-xs text-muted">
              <tr>
                <th className="px-3 py-2 font-medium">名称</th>
                <th className="px-3 py-2 font-medium">类型</th>
                <th className="px-3 py-2 font-medium">位置</th>
                <th className="px-3 py-2 font-medium">使用者</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((e) => {
                const u = usageOf(e, tasks.data ?? [], repos.data ?? [])
                return (
                  <tr key={e.id} className="border-b border-border last:border-0 hover:bg-surface-hover">
                    <td className="px-3 py-2 font-medium">{e.name}</td>
                    <td className="px-3 py-2">
                      <Badge>{kindLabels[e.kind]}</Badge>
                    </td>
                    <td className="max-w-xs px-3 py-2 font-mono text-xs">
                      <TruncateText className="truncate">{locationSummary(e)}</TruncateText>
                    </td>
                    <td className="px-3 py-2 text-xs">
                      {u.tasks.length === 0 && u.repos.length === 0 ? (
                        <span className="text-muted">未使用</span>
                      ) : (
                        <div className="flex flex-wrap gap-1">
                          {u.tasks.map((t) => (
                            <Badge key={t.id} tone="accent">
                              任务：{t.name}
                            </Badge>
                          ))}
                          {u.repos.map((r) => (
                            <Badge key={r.id}>备份库：{r.name}</Badge>
                          ))}
                        </div>
                      )}
                    </td>
                    <td className="px-3 py-2">
                      <div className="flex justify-end gap-1">
                        <RowAction label="测试连接" onClick={() => probe(e)}>
                          <Plug className="size-4" />
                        </RowAction>
                        <RowAction label="编辑" onClick={() => setDialog({ endpoint: e })}>
                          <Pencil className="size-4" />
                        </RowAction>
                        <RowAction label="删除" onClick={() => remove(e)}>
                          <Trash2 className="size-4" />
                        </RowAction>
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </Card>
      )}

      <EndpointDialog
        open={dialog !== null}
        onOpenChange={(o) => !o && setDialog(null)}
        endpoint={dialog?.endpoint}
        onSaved={(saved) => {
          setDialog(null)
          toast.success(`已保存「${saved.name}」`)
          void qc.invalidateQueries({ queryKey: qk.endpoints })
        }}
      />
    </div>
  )
}

function RowAction({ label, onClick, children }: { label: string; onClick(): void; children: ReactNode }) {
  return (
    <Button size="icon" variant="ghost" aria-label={label} tooltip={label} onClick={onClick}>
      {children}
    </Button>
  )
}
