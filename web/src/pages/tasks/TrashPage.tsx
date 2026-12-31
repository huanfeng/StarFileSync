import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { Button, Card, cn, Dialog, Label, Switch, TopBar } from '@star/ui'
import { api, type MirrorTarget, type Task, type TrashRestoreResult } from '../../api'
import { formatBytes, formatTime } from '../../components/format'
import { PathField } from '../../components/PathField'
import { Segmented } from '../../components/Segmented'
import { SelectField } from '../../components/SelectField'
import { useDiscardGuard } from '../../lib/dialogForm'
import { useEndpoints, useTasks } from '../../lib/queries'
import { ErrorBar } from '../repos/ErrorBar'

const TRASH_DIR = '.starfilesync-trash'
const dayRe = /^\d{4}-\d{2}-\d{2}$/
const linkCls = 'text-accent hover:underline'

const joinPath = (...parts: string[]) => parts.map((p) => p.replace(/^\/+|\/+$/g, '')).filter(Boolean).join('/')

/** 镜像任务的回收站：按日期浏览被删除、被覆盖的旧文件，并还原 */
export function TrashPage() {
  const { id = '' } = useParams()
  const tasks = useTasks()
  const endpoints = useEndpoints()
  const [targetIdx, setTargetIdx] = useState(0)

  const task = tasks.data?.find((t) => t.id === id)
  const target = task?.mirrorTargets[targetIdx]
  const targetName = (m: MirrorTarget) =>
    `${endpoints.data?.find((e) => e.id === m.endpointId)?.name ?? m.endpointId}:/${m.subPath.replace(/^\/+/, '')}`

  if (tasks.isPending) return <p className="text-sm text-muted">加载中…</p>
  return (
    <div className="flex flex-col gap-4">
      <TopBar title={task ? `回收站 · ${task.name}` : '回收站'} />
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" size="sm" className="-ml-3" asChild>
          <Link to="/tasks">
            <ArrowLeft className="size-4" />
            任务
          </Link>
        </Button>
        {task && task.mirrorTargets.length > 1 && (
          <SelectField
            label="镜像目标"
            hideLabel
            className="w-72"
            value={String(targetIdx)}
            onValueChange={(v) => setTargetIdx(Number(v))}
            options={task.mirrorTargets.map((m, i) => ({ value: String(i), label: targetName(m) }))}
          />
        )}
      </div>
      <ErrorBar message={tasks.error?.message} />
      {!task || !target ? (
        !tasks.error && <Card className="p-8 text-center text-sm text-muted">任务不存在，或不是镜像任务</Card>
      ) : (
        <TargetTrash key={targetIdx} task={task} target={target} />
      )}
    </div>
  )
}

function TargetTrash({ task, target }: { task: Task; target: MirrorTarget }) {
  const [picked, setPicked] = useState('')
  const root = joinPath(target.subPath, TRASH_DIR)
  const list = useQuery({
    queryKey: ['trash', target.endpointId, root],
    queryFn: () => api.listEndpointFiles(target.endpointId, root),
  })
  const days = (list.data?.entries ?? [])
    .filter((e) => e.isDir && dayRe.test(e.name))
    .map((e) => e.name)
    .sort()
    .reverse()
  const day = days.includes(picked) ? picked : days[0]
  const keep = task.mirror.trashDays

  return (
    <>
      <p className="text-sm text-muted">
        {keep > 0
          ? `镜像时被删除、被覆盖的旧文件按日期放在这里，保留 ${keep} 天。同一文件一天内多次变化时，只留当天最后一次被替换的版本。`
          : '这个任务没有开启回收站，被删除或覆盖的文件不会保留。可以在任务的高级选项里开启。'}
      </p>
      <ErrorBar message={list.error?.message ?? (list.data?.error && `读取回收站失败：${list.data.error}`)} />
      {list.isPending ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : !day ? (
        !list.error && !list.data?.error && <Card className="p-8 text-center text-sm text-muted">回收站是空的</Card>
      ) : (
        <div className="grid gap-4 lg:grid-cols-[12rem_minmax(0,1fr)]">
          <Card className="flex max-h-[70vh] flex-col gap-0.5 overflow-y-auto p-2">
            {days.map((d) => (
              <button
                key={d}
                type="button"
                aria-pressed={d === day}
                onClick={() => setPicked(d)}
                className={cn(
                  'rounded-lg px-3 py-1.5 text-left text-sm',
                  d === day ? 'bg-accent-soft font-medium text-accent' : 'hover:bg-surface-hover',
                )}
              >
                {d}
              </button>
            ))}
          </Card>
          <div className="min-w-0">
            <DayFiles key={day} task={task} target={target} root={root} day={day} />
          </div>
        </div>
      )}
    </>
  )
}

function DayFiles({ task, target, root, day }: { task: Task; target: MirrorTarget; root: string; day: string }) {
  const [path, setPath] = useState('')
  const [restoring, setRestoring] = useState<string | null>(null)
  const dir = joinPath(root, day, path)
  const ls = useQuery({
    queryKey: ['trash', target.endpointId, dir],
    queryFn: () => api.listEndpointFiles(target.endpointId, dir),
  })
  const entries = [...(ls.data?.entries ?? [])].sort((a, b) => Number(b.isDir) - Number(a.isDir) || a.name.localeCompare(b.name))
  const parts = path ? path.split('/') : []

  return (
    <div className="flex flex-col gap-3">
      <ErrorBar message={ls.error?.message ?? ls.data?.error} />
      <nav aria-label="路径" className="flex flex-wrap items-center gap-1 text-sm">
        <button type="button" className={linkCls} onClick={() => setPath('')}>
          {day}
        </button>
        {parts.map((p, i) => (
          <span key={i} className="flex items-center gap-1">
            <span className="text-muted">/</span>
            <button type="button" className={linkCls} onClick={() => setPath(parts.slice(0, i + 1).join('/'))}>
              {p}
            </button>
          </span>
        ))}
        <Button size="sm" className="ml-auto" disabled={entries.length === 0} onClick={() => setRestoring(path)}>
          <RotateCcw className="size-3.5" />
          {path ? '还原当前目录' : '还原当天全部'}
        </Button>
      </nav>
      <Card className="overflow-x-auto">
        <table className="w-full whitespace-nowrap text-sm">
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
                  {e.isDir ? (
                    <button type="button" className={linkCls} onClick={() => setPath(joinPath(path, e.name))}>
                      {e.name}/
                    </button>
                  ) : (
                    e.name
                  )}
                </td>
                <td className="px-3 py-1.5">{e.isDir ? '-' : formatBytes(e.size)}</td>
                <td className="px-3 py-1.5">{e.isDir ? '-' : formatTime(e.modTime)}</td>
                <td className="px-3 py-1.5 text-right">
                  <button
                    type="button"
                    className={linkCls}
                    aria-label={`还原 ${e.name}`}
                    onClick={() => setRestoring(joinPath(path, e.name))}
                  >
                    还原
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
      {ls.data?.truncated && (
        <p className="text-xs text-muted">这个目录的内容太多，只显示前 {entries.length} 项；还原整个目录时会包含全部文件。</p>
      )}
      {restoring !== null && (
        <TrashRestoreDialog task={task} target={target} day={day} path={restoring} onClose={() => setRestoring(null)} />
      )}
    </div>
  )
}

function TrashRestoreDialog({
  task,
  target,
  day,
  path,
  onClose,
}: {
  task: Task
  target: MirrorTarget
  day: string
  path: string
  onClose(): void
}) {
  const [to, setTo] = useState<'source' | 'dir'>('source')
  const [destDir, setDestDir] = useState('')
  const [overwrite, setOverwrite] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [result, setResult] = useState<TrashRestoreResult | null>(null)
  const { cancel, confirmNode } = useDiscardGuard(result === null && (destDir !== '' || overwrite), onClose)

  async function submit() {
    setErr(null)
    setResult(null)
    setBusy(true)
    try {
      setResult(
        await api.restoreTrash(task.id, {
          endpointId: target.endpointId,
          subPath: target.subPath,
          day,
          path,
          destDir: to === 'dir' ? destDir.trim() : '',
          overwrite,
        }),
      )
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      title="从回收站还原"
      description={
        <span className="break-all">
          {day} 的 {path ? `/${path}` : '全部文件'}
        </span>
      }
      className="max-w-md"
      dirty={result === null && (destDir !== '' || overwrite)}
      footer={
        <>
          <Button onClick={() => void cancel()}>关闭</Button>
          <Button variant="primary" loading={busy} disabled={to === 'dir' && destDir.trim() === ''} onClick={submit}>
            开始还原
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <ErrorBar message={err} />
        {result && (
          <div
            role="status"
            className={cn(
              'rounded-xl px-3 py-2 text-sm break-all',
              result.failed > 0 ? 'bg-danger-soft text-danger' : 'bg-success-soft text-success',
            )}
          >
            已还原 {result.files} 个文件，{formatBytes(result.bytes)}
            {result.skipped > 0 && `；${result.skipped} 个已存在，已跳过`}
            {result.failed > 0 && `；${result.failed} 个失败，例如 ${result.firstError}`}
          </div>
        )}
        <Segmented<'source' | 'dir'>
          label="还原位置"
          value={to}
          onChange={(v) => setTo(v)}
          options={[
            { value: 'source', label: '源目录' },
            { value: 'dir', label: '其他目录' },
          ]}
        />
        {to === 'source' ? (
          <p className="text-xs text-muted">放回源目录的原位置，下次镜像会同步到目标。回收站里的文件仍会保留到期满。</p>
        ) : (
          <PathField
            label="目标目录"
            value={destDir}
            onChange={setDestDir}
            source={{ kind: 'local' }}
            placeholder="/path/to/restore"
            hint="运行 StarFileSync 的机器上的绝对路径"
          />
        )}
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <Switch id="trash-overwrite" checked={overwrite} onCheckedChange={setOverwrite} />
            <Label htmlFor="trash-overwrite">覆盖已存在的文件</Label>
          </div>
          <p className="text-xs text-muted">要找回被改写前的内容时需要打开；现有文件会被旧版本替换。</p>
        </div>
        {confirmNode}
      </div>
    </Dialog>
  )
}
