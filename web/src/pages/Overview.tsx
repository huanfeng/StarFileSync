import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Archive, FolderSearch, Pause, Play, PlayCircle, Plus, RefreshCw, Square, TriangleAlert } from 'lucide-react'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'
import { Badge, Button, Card, TopBar, TruncateText, useConfirm } from '@star/ui'
import { api, type Task, type TaskStatus } from '../api'
import { formatBytes, formatTime } from '../components/format'
import { StatusBadge } from '../components/StatusBadge'
import { qk, usePause, useStatus, useTasks } from '../lib/queries'
import { sourcesText } from './tasks/wizardModel'

function NewTaskButton() {
  return (
    <Button variant="primary" asChild>
      <Link to="/tasks/new">
        <Plus className="size-4" />
        新建任务
      </Link>
    </Button>
  )
}

export function Overview() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const tasks = useTasks()
  const status = useStatus()
  const pause = usePause()
  const paused = pause.data?.paused ?? false
  const [busy, setBusy] = useState(false)
  // 已请求停止的任务：保持「停止」禁用直到运行结束（否则再点会得到 409）
  const [stopping, setStopping] = useState<ReadonlySet<string>>(new Set())
  // 每次拿到新状态时（渲染期间调整，见 React「根据 props 调整 state」）移除已不在运行的任务
  const [seenStatus, setSeenStatus] = useState(status.data)
  if (status.data !== seenStatus) {
    setSeenStatus(status.data)
    if (stopping.size > 0) {
      const still = [...stopping].filter((id) => status.data?.some((s) => s.taskId === id && s.running))
      if (still.length !== stopping.size) setStopping(new Set(still))
    }
  }

  function unmarkStopping(id: string) {
    setStopping((s) => {
      const n = new Set(s)
      n.delete(id)
      return n
    })
  }

  const refreshStatus = () => qc.invalidateQueries({ queryKey: qk.status })

  async function run(t: Task) {
    try {
      await api.runTask(t.id)
      await refreshStatus()
    } catch (e) {
      toast.error(`无法运行「${t.name}」：${(e as Error).message}`)
    }
  }

  async function togglePause(next: boolean) {
    if (busy) return
    setBusy(true)
    try {
      await api.setPause(next)
      await qc.invalidateQueries({ queryKey: qk.pause })
    } catch (e) {
      toast.error(`无法${next ? '暂停' : '恢复'}自动运行：${(e as Error).message}`)
    } finally {
      setBusy(false)
    }
  }

  async function runAll() {
    if (busy) return
    setBusy(true)
    try {
      const r = await api.runAll()
      toast.success(`已触发 ${r.count} 个任务`)
      await refreshStatus()
    } catch (e) {
      toast.error(`无法运行全部任务：${(e as Error).message}`)
    } finally {
      setBusy(false)
    }
  }

  async function stop(t: Task) {
    const ok = await ask({
      title: `确定停止「${t.name}」的本次运行？`,
      body:
        t.mode === 'mirror'
          ? '已复制到目标的文件会保留，下次运行会继续。'
          : '已传输的内容会保留，下次运行会继续。',
      confirmLabel: '停止',
      danger: true,
    })
    if (!ok) return
    setStopping((s) => new Set(s).add(t.id))
    try {
      await api.cancelTask(t.id)
      toast.success('已请求停止')
    } catch (e) {
      // 409：运行已结束
      toast.error(`无法停止「${t.name}」：${(e as Error).message}`)
      unmarkStopping(t.id)
    } finally {
      void refreshStatus()
    }
  }

  async function confirmRun(t: Task, message: string) {
    const ok = await ask({
      title: `确认执行一次「${t.name}」？`,
      body: `将跳过一次防护直接执行：${message}`,
      confirmLabel: '确认执行',
      danger: true,
    })
    if (!ok) return
    try {
      await api.confirmTask(t.id)
      await refreshStatus()
    } catch (e) {
      // 409：已经没有需要确认的事项，后端会说明原因
      toast.error(`无法确认「${t.name}」：${(e as Error).message}`)
      void refreshStatus()
    }
  }

  const list = tasks.data ?? []
  const loadError = tasks.error ?? status.error

  return (
    <div className="flex flex-col gap-4">
      <TopBar title="概览" />
      {confirmNode}
      {paused && (
        <div
          role="status"
          className="flex items-center justify-between gap-3 rounded-xl bg-warning-soft px-3 py-2 text-sm text-warning"
        >
          <span>所有任务已暂停（定时与文件监听不会触发）</span>
          <Button size="sm" disabled={busy} onClick={() => togglePause(false)}>
            恢复
          </Button>
        </div>
      )}
      {list.length > 0 && (
        <div className="flex flex-wrap justify-end gap-2">
          <Button disabled={busy} onClick={runAll}>
            <PlayCircle className="size-4" />
            全部运行
          </Button>
          {!paused && (
            <Button disabled={busy} onClick={() => togglePause(true)}>
              <Pause className="size-4" />
              暂停自动运行
            </Button>
          )}
          <NewTaskButton />
        </div>
      )}
      {loadError && (
        <div role="alert" className="rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
          加载失败：{loadError.message}
        </div>
      )}
      {tasks.isPending ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : list.length === 0 ? (
        <Card className="flex flex-col items-center gap-3 p-10 text-center">
          <h2 className="text-base font-semibold">暂无任务</h2>
          <p className="max-w-md text-sm text-muted">
            备份会把源目录保存为多个可浏览、可恢复的版本；镜像则让目标目录始终与源目录保持一模一样。
          </p>
          <NewTaskButton />
        </Card>
      ) : (
        <div className="flex flex-col gap-3">
          {list.map((t) => (
            <TaskRow
              key={t.id}
              task={t}
              st={status.data?.find((s) => s.taskId === t.id)}
              stopping={stopping.has(t.id)}
              onRun={() => run(t)}
              onStop={() => stop(t)}
              onConfirm={(msg) => confirmRun(t, msg)}
            />
          ))}
        </div>
      )}
    </div>
  )
}

function TaskRow({
  task: t,
  st,
  stopping,
  onRun,
  onStop,
  onConfirm,
}: {
  task: Task
  st: TaskStatus | undefined
  stopping: boolean
  onRun(): void
  onStop(): void
  onConfirm(message: string): void
}) {
  const running = st?.running ?? false
  const ModeIcon = t.mode === 'mirror' ? RefreshCw : Archive
  return (
    <Card className="flex flex-col gap-3 p-4">
      <div className="flex justify-between gap-3 max-sm:flex-col sm:items-center">
        <div className="flex min-w-0 items-center gap-2">
          <ModeIcon className="size-4 shrink-0 text-muted" aria-label={t.mode === 'mirror' ? '镜像' : '备份'} />
          <TruncateText as="span" className="max-w-[60%] shrink-0 truncate font-medium">
            {t.name}
          </TruncateText>
          <TruncateText as="span" className="truncate font-mono text-xs text-muted">
            {t.sourcePaths?.length ? sourcesText(t.sourcePaths) : t.sourcePath}
          </TruncateText>
          {!t.enabled && <Badge className="shrink-0 whitespace-nowrap">已停用</Badge>}
        </div>
        <div className="flex shrink-0 gap-2">
          {t.mode === 'backup' && (
            <Button size="sm" asChild>
              <Link to={`/browse?task=${encodeURIComponent(t.id)}`}>
                <FolderSearch className="size-4" />
                浏览版本
              </Link>
            </Button>
          )}
          {running && (
            <Button size="sm" disabled={stopping} onClick={onStop}>
              <Square className="size-3.5" />
              停止
            </Button>
          )}
          <Button size="sm" variant="primary" disabled={running} onClick={onRun}>
            <Play className="size-3.5" />
            立即运行
          </Button>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-1 text-sm text-muted">
        <span className="flex items-center gap-1.5">
          上次结果：
          <StatusBadge status={running ? 'running' : st?.blocked ? 'blocked' : (st?.lastStatus ?? '')} />
          {st?.pending && <span className="text-xs">已排队</span>}
        </span>
        <span>下次运行：{formatTime(st?.nextRun)}</span>
        <span>上次完成：{formatTime(st?.lastFinished)}</span>
      </div>
      {st?.blocked && !running && (
        <div className="flex items-center justify-between gap-3 rounded-xl bg-warning-soft px-3 py-2 text-sm text-warning">
          <span>{st.blockedMessage}</span>
          <Button size="sm" onClick={() => onConfirm(st.blockedMessage)}>
            确认执行一次
          </Button>
        </div>
      )}
      {st?.watchDegraded && (
        <div className="flex items-center gap-2 rounded-xl bg-warning-soft px-3 py-1.5 text-xs text-warning">
          <TriangleAlert className="size-3.5" />
          文件监听已降级，改为每 10 分钟扫描一次
        </div>
      )}
      {running && st?.mirrorProgress && (
        <div className="rounded-xl bg-accent-soft px-3 py-1.5 text-xs text-accent">
          已检查 {st.mirrorProgress.checkedFiles} 个文件，传输 {st.mirrorProgress.transferredFiles} 个（
          {formatBytes(st.mirrorProgress.transferredBytes)}），删除 {st.mirrorProgress.deletes} 个
        </div>
      )}
      {running && st?.progress && (
        <div className="rounded-xl bg-accent-soft px-3 py-1.5 text-xs text-accent">
          <div>
            已处理 {st.progress.hashedFiles} 个文件，{formatBytes(st.progress.hashedBytes)}（已上传{' '}
            {formatBytes(st.progress.uploadedBytes)}）
          </div>
          <div className="truncate font-mono">当前：{st.progress.currentPath}</div>
        </div>
      )}
    </Card>
  )
}
