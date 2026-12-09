import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, Download, RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api, fileUrl, zipUrl, type Snapshot } from '../api'
import { formatBytes, formatTime } from '../components/format'
import { PathField } from '../components/PathField'
import { Badge } from '../components/ui/badge'
import { Button } from '../components/ui/button'
import { Card } from '../components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../components/ui/dialog'
import { SelectField } from '../components/SelectField'
import { SelectItem } from '../components/ui/select'
import { Switch } from '../components/ui/switch'
import { Label } from '../components/ui/label'
import { useRepos, useTasks } from '../lib/queries'

const PAGE = 200
/** Radix Select 不允许空字符串值，用它表示「不按任务过滤」 */
const ALL_TASKS = '__all__'

function ErrorBar({ message }: { message: string | null | undefined }) {
  if (!message) return null
  return (
    <div role="alert" className="rounded-sm bg-danger-soft px-3 py-2 text-sm text-danger">
      {message}
    </div>
  )
}

function RestoreDialog({
  repoId,
  snap,
  path,
  onClose,
}: {
  repoId: string
  snap: string
  path: string
  onClose: () => void
}) {
  const [destDir, setDestDir] = useState('')
  const [overwrite, setOverwrite] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [result, setResult] = useState<{ files: number; dirs: number; bytes: number } | null>(null)

  async function submit() {
    setErr(null)
    setResult(null)
    setBusy(true)
    try {
      setResult(await api.restore(repoId, snap, { path, destDir: destDir.trim(), overwrite }))
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>恢复到…</DialogTitle>
          <DialogDescription className="break-all">源路径：/{path}</DialogDescription>
        </DialogHeader>
        <ErrorBar message={err} />
        {result && (
          <div role="status" className="rounded-sm bg-success-soft px-3 py-2 text-sm text-success">
            恢复完成：{result.files} 个文件，{result.dirs} 个目录，{formatBytes(result.bytes)}
          </div>
        )}
        <PathField
          label="目标目录"
          value={destDir}
          onChange={setDestDir}
          source={{ kind: 'local' }}
          placeholder="/path/to/restore"
          hint="服务器上的绝对路径"
        />
        <div className="flex items-center gap-2">
          <Switch id="restore-overwrite" checked={overwrite} onCheckedChange={setOverwrite} />
          <Label htmlFor="restore-overwrite">覆盖已存在的文件</Label>
        </div>
        <DialogFooter>
          <Button onClick={onClose}>关闭</Button>
          <Button variant="primary" disabled={busy || destDir.trim() === ''} onClick={submit}>
            开始恢复
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

const linkCls = 'text-accent hover:underline'

function Directory({ repoId, snap }: { repoId: string; snap: Snapshot }) {
  const [path, setPath] = useState('')
  const [offset, setOffset] = useState(0)
  const [restorePath, setRestorePath] = useState<string | null>(null)
  const ls = useQuery({
    queryKey: ['ls', repoId, snap.id, path, offset],
    queryFn: () => api.lsSnapshot(repoId, snap.id, path, offset, PAGE),
  })

  function enter(p: string) {
    setPath(p)
    setOffset(0)
  }
  const entries = ls.data?.entries ?? []
  const total = ls.data?.total ?? 0
  const join = (name: string) => (path ? `${path}/${name}` : name)
  const parts = path ? path.split('/') : []
  const pages = Math.max(1, Math.ceil(total / PAGE))

  return (
    <div className="flex flex-col gap-3">
      <ErrorBar message={ls.error?.message} />
      <nav aria-label="路径" className="flex flex-wrap items-center gap-1 text-sm">
        <button className={linkCls} onClick={() => enter('')}>
          根目录
        </button>
        {parts.map((p, i) => (
          <span key={i} className="flex items-center gap-1">
            <span className="text-muted">/</span>
            <button className={linkCls} onClick={() => enter(parts.slice(0, i + 1).join('/'))}>
              {p}
            </button>
          </span>
        ))}
        <span className="ml-auto flex gap-2">
          <Button size="sm" asChild>
            <a href={zipUrl(repoId, snap.id, path)}>
              <Download className="size-3.5" />
              打包下载当前目录
            </a>
          </Button>
          <Button size="sm" onClick={() => setRestorePath(path)}>
            <RotateCcw className="size-3.5" />
            恢复当前目录到…
          </Button>
        </span>
      </nav>
      <Card className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead className="border-b border-border text-left text-xs text-muted">
            <tr>
              <th className="px-3 py-2 font-medium">名称</th>
              <th className="px-3 py-2 font-medium">大小</th>
              <th className="px-3 py-2 font-medium">修改时间</th>
              <th className="px-3 py-2" />
            </tr>
          </thead>
          <tbody>
            {entries.map((e) => (
              <tr key={e.name} className="border-b border-border last:border-0 hover:bg-surface-hover">
                <td className="px-3 py-1.5">
                  {e.dir ? (
                    <button className={linkCls} onClick={() => enter(join(e.name))}>
                      {e.name}/
                    </button>
                  ) : (
                    e.name
                  )}
                </td>
                <td className="px-3 py-1.5">{e.dir ? '-' : formatBytes(e.size)}</td>
                <td className="px-3 py-1.5">{formatTime(e.modTime)}</td>
                <td className="flex justify-end gap-3 px-3 py-1.5">
                  {e.dir ? (
                    <a className={linkCls} href={zipUrl(repoId, snap.id, join(e.name))}>
                      下载 zip
                    </a>
                  ) : (
                    <a className={linkCls} href={fileUrl(repoId, snap.id, join(e.name))}>
                      下载
                    </a>
                  )}
                  <button className={linkCls} onClick={() => setRestorePath(join(e.name))}>
                    恢复到…
                  </button>
                </td>
              </tr>
            ))}
            {!ls.isPending && entries.length === 0 && (
              <tr>
                <td colSpan={4} className="px-3 py-6 text-center text-muted">
                  目录为空
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </Card>
      {total > PAGE && (
        <div className="flex items-center gap-2 text-sm">
          <Button disabled={offset === 0} onClick={() => setOffset(offset - PAGE)}>
            上一页
          </Button>
          <span>
            第 {offset / PAGE + 1} / {pages} 页（共 {total} 项）
          </span>
          <Button disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            下一页
          </Button>
        </div>
      )}
      {restorePath !== null && (
        <RestoreDialog repoId={repoId} snap={snap.id} path={restorePath} onClose={() => setRestorePath(null)} />
      )}
    </div>
  )
}

export function Browse() {
  const [params, setParams] = useSearchParams()
  const repos = useRepos()
  const tasks = useTasks()
  const [pickedRepo, setPickedRepo] = useState('')
  const [snap, setSnap] = useState<Snapshot | null>(null)

  const taskId = params.get('task') ?? ''
  const task = tasks.data?.find((t) => t.id === taskId)
  // 带 ?task= 且还没手动选备份库时，默认用该任务的第一个备份库
  const repoId = pickedRepo || task?.targetRepoIds[0] || ''
  const repoTasks = (tasks.data ?? []).filter((t) => t.mode === 'backup' && t.targetRepoIds.includes(repoId))

  const snaps = useQuery({
    queryKey: ['snapshots', repoId, taskId],
    queryFn: () => api.listSnapshots(repoId, taskId || undefined),
    enabled: repoId !== '' && (taskId === '' || task !== undefined),
  })

  function pickRepo(id: string) {
    setPickedRepo(id)
    setSnap(null)
    // 任务不属于新选的备份库时去掉任务过滤
    if (task && !task.targetRepoIds.includes(id)) setParams({}, { replace: true })
  }
  function pickTask(id: string) {
    setSnap(null)
    setParams(id === ALL_TASKS ? {} : { task: id }, { replace: true })
  }

  const list = snaps.data ?? []
  return (
    <div className="flex flex-col gap-4">
      <ErrorBar message={repos.error?.message ?? snaps.error?.message} />
      <div className="grid max-w-2xl gap-3 sm:grid-cols-2">
        <SelectField label="备份库" value={repoId} onValueChange={pickRepo} placeholder="请选择备份库">
          {(repos.data ?? []).map((r) => (
            <SelectItem key={r.id} value={r.id}>
              {r.name}
            </SelectItem>
          ))}
        </SelectField>
        {repoId && (
          <SelectField label="任务" value={taskId || ALL_TASKS} onValueChange={pickTask}>
            <SelectItem value={ALL_TASKS}>全部任务</SelectItem>
            {repoTasks.map((t) => (
              <SelectItem key={t.id} value={t.id}>
                {t.name}
              </SelectItem>
            ))}
          </SelectField>
        )}
      </div>
      {repoId && !snap && (
        <Card className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="border-b border-border text-left text-xs text-muted">
              <tr>
                <th className="px-3 py-2 font-medium">来源</th>
                <th className="px-3 py-2 font-medium">时间</th>
                <th className="px-3 py-2 font-medium">文件数</th>
                <th className="px-3 py-2 font-medium">大小</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((s) => (
                <tr key={s.id} className="border-b border-border last:border-0 hover:bg-surface-hover">
                  <td className="px-3 py-2">
                    {s.source}
                    {s.partial && (
                      <Badge tone="warning" className="ml-2">
                        部分
                      </Badge>
                    )}
                  </td>
                  <td className="px-3 py-2">{formatTime(s.startTime)}</td>
                  <td className="px-3 py-2">{s.files}</td>
                  <td className="px-3 py-2">{formatBytes(s.bytes)}</td>
                  <td className="px-3 py-2 text-right">
                    <Button size="sm" onClick={() => setSnap(s)}>
                      浏览
                    </Button>
                  </td>
                </tr>
              ))}
              {!snaps.isPending && list.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-3 py-6 text-center text-muted">
                    暂无版本
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </Card>
      )}
      {repoId && snap && (
        <>
          <div>
            <Button variant="ghost" size="sm" onClick={() => setSnap(null)}>
              <ArrowLeft className="size-4" />
              返回版本列表
            </Button>
          </div>
          <Directory key={snap.id} repoId={repoId} snap={snap} />
        </>
      )}
    </div>
  )
}
