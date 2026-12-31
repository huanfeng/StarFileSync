import { useQueryClient } from '@tanstack/react-query'
import { ArchiveRestore, FolderSearch, Pencil, Play, Plus, Trash2, X } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { toast } from 'sonner'
import { Badge, Button, Card, TopBar, TruncateText, useConfirm } from '@star/ui'
import { api, type Endpoint, type Repo, type Task } from '../../api'
import { qk, useEndpoints, useRepos, useTasks } from '../../lib/queries'
import { describeSchedule, sourcesText } from './wizardModel'

function sourceText(t: Task, endpoints: Endpoint[]): string {
  if (t.sourcePaths?.length) return sourcesText(t.sourcePaths)
  if (!t.sourceEndpointId) return t.sourcePath
  const name = endpoints.find((e) => e.id === t.sourceEndpointId)?.name ?? t.sourceEndpointId
  return `${name}:/${t.sourcePath.replace(/^\/+/, '')}`
}

function Targets({ t, endpoints, repos }: { t: Task; endpoints: Endpoint[]; repos: Repo[] }) {
  const items =
    t.mode === 'mirror'
      ? t.mirrorTargets.map((m) => {
          const name = endpoints.find((e) => e.id === m.endpointId)?.name ?? m.endpointId
          return `${name}:/${m.subPath.replace(/^\/+/, '')}`
        })
      : t.targetRepoIds.map((id) => repos.find((r) => r.id === id)?.name ?? id)
  return (
    <div className="flex flex-wrap gap-1">
      {items.map((s, i) => (
        <span key={i} className={t.mode === 'mirror' ? 'font-mono text-xs' : undefined}>
          {s}
          {i < items.length - 1 && '、'}
        </span>
      ))}
    </div>
  )
}

/** 任务列表 */
export function TaskList() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const tasks = useTasks()
  const endpoints = useEndpoints()
  const repos = useRepos()
  const [error, setError] = useState<string | null>(null)

  async function run(t: Task) {
    try {
      await api.runTask(t.id)
      toast.success(`已触发「${t.name}」`)
      void qc.invalidateQueries({ queryKey: qk.status })
    } catch (e) {
      toast.error(`无法运行「${t.name}」：${(e as Error).message}`)
    }
  }

  async function remove(t: Task) {
    const ok = await ask({
      title: `删除任务「${t.name}」？`,
      body:
        t.mode === 'backup'
          ? '只删除任务本身，备份库和其中的历史版本都会保留。'
          : '只删除任务本身，不会删除镜像目标里的文件。',
      confirmLabel: '删除',
      danger: true,
    })
    if (!ok) return
    setError(null)
    try {
      await api.deleteTask(t.id)
      toast.success(`已删除「${t.name}」`)
      await qc.invalidateQueries({ queryKey: qk.tasks })
    } catch (e) {
      setError(`无法删除「${t.name}」：${(e as Error).message}`)
    }
  }

  const list = tasks.data ?? []
  const loadError = tasks.error ?? endpoints.error ?? repos.error

  return (
    <div className="flex flex-col gap-4">
      <TopBar title="任务" />
      {confirmNode}
      <div className="flex items-center justify-between gap-x-4 gap-y-3 max-sm:flex-col max-sm:items-start">
        <p className="text-sm text-muted">备份保留多个历史版本；镜像使目标与源保持一致。</p>
        <Button variant="primary" onClick={() => navigate('/tasks/new')}>
          <Plus className="size-4" />
          新建任务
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

      {tasks.isPending ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : list.length === 0 ? (
        <Card className="flex flex-col items-center gap-3 p-8 text-center">
          <p className="text-sm text-muted">暂无任务</p>
          <Button variant="primary" onClick={() => navigate('/tasks/new')}>
            <Plus className="size-4" />
            新建任务
          </Button>
        </Card>
      ) : (
        <Card className="overflow-x-auto">
          <table className="w-full whitespace-nowrap text-sm">
            <thead className="border-b border-border text-left text-xs text-muted">
              <tr>
                <th className="px-3 py-2 font-medium">名称</th>
                <th className="px-3 py-2 font-medium">模式</th>
                <th className="px-3 py-2 font-medium">源</th>
                <th className="px-3 py-2 font-medium">目标</th>
                <th className="px-3 py-2 font-medium">运行计划</th>
                <th className="px-3 py-2 font-medium">启用</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((t) => (
                <tr key={t.id} className="border-b border-border last:border-0 hover:bg-surface-hover">
                  <td className="px-3 py-2 font-medium">{t.name}</td>
                  <td className="px-3 py-2">
                    <Badge tone={t.mode === 'mirror' ? 'accent' : 'neutral'}>{t.mode === 'mirror' ? '镜像' : '备份'}</Badge>
                  </td>
                  <td className="max-w-48 px-3 py-2 font-mono text-xs">
                    <TruncateText className="truncate">{sourceText(t, endpoints.data ?? [])}</TruncateText>
                  </td>
                  <td className="px-3 py-2">
                    <Targets t={t} endpoints={endpoints.data ?? []} repos={repos.data ?? []} />
                  </td>
                  <td className="px-3 py-2 whitespace-nowrap">
                    {describeSchedule(t.schedule)}
                    {t.watch && <span className="ml-1 text-xs text-muted">+ 监听</span>}
                  </td>
                  <td className="px-3 py-2">
                    {t.enabled ? <Badge tone="success">启用</Badge> : <Badge>已停用</Badge>}
                  </td>
                  <td className="px-3 py-2">
                    <div className="flex justify-end gap-1">
                      <RowAction label="运行" onClick={() => run(t)}>
                        <Play className="size-4" />
                      </RowAction>
                      <RowAction label="编辑" onClick={() => navigate(`/tasks/${t.id}`)}>
                        <Pencil className="size-4" />
                      </RowAction>
                      {t.mode === 'backup' && (
                        <RowAction label="浏览版本" onClick={() => navigate(`/repos/${encodeURIComponent(t.targetRepoIds[0] ?? '')}?task=${encodeURIComponent(t.id)}`)}>
                          <FolderSearch className="size-4" />
                        </RowAction>
                      )}
                      {t.mode === 'mirror' && (
                        <RowAction label="回收站" onClick={() => navigate(`/tasks/${t.id}/trash`)}>
                          <ArchiveRestore className="size-4" />
                        </RowAction>
                      )}
                      <RowAction label="删除" onClick={() => remove(t)}>
                        <Trash2 className="size-4" />
                      </RowAction>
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

function RowAction({ label, onClick, children }: { label: string; onClick(): void; children: ReactNode }) {
  return (
    <Button size="icon" variant="ghost" aria-label={label} tooltip={label} onClick={onClick}>
      {children}
    </Button>
  )
}
