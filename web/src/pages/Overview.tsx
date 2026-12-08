import { useCallback, useEffect, useState } from 'react'
import { api, type Task, type TaskStatus } from '../api'
import { formatBytes, formatTime } from '../components/format'
import { StatusBadge } from '../components/StatusBadge'
import { btnCls, ErrorBox, PageHeader, primaryBtnCls } from '../components/ui'

export function Overview() {
  const [tasks, setTasks] = useState<Task[]>([])
  const [statuses, setStatuses] = useState<TaskStatus[]>([])
  const [err, setErr] = useState<string | null>(null)

  const poll = useCallback(() => {
    api
      .status()
      .then((s) => setStatuses(s))
      .catch((e) => setErr(e.message))
  }, [])

  useEffect(() => {
    api.listTasks().then(setTasks).catch((e) => setErr(e.message))
    poll()
    const t = setInterval(poll, 2000)
    return () => clearInterval(t)
  }, [poll])

  async function run(id: string) {
    setErr(null)
    try {
      await api.runTask(id)
      poll()
    } catch (e) {
      setErr((e as Error).message)
    }
  }

  async function confirmRun(t: Task, message: string) {
    if (!window.confirm(`将跳过一次防护直接执行：${message}。确定？`)) return
    setErr(null)
    try {
      await api.confirmTask(t.id)
      poll()
    } catch (e) {
      setErr((e as Error).message)
    }
  }

  return (
    <>
      <PageHeader title="概览" />
      <ErrorBox message={err} />
      {tasks.length === 0 && <p className="text-sm text-gray-500">暂无任务</p>}
      <div className="space-y-3">
        {tasks.map((t) => {
          const st = statuses.find((s) => s.taskId === t.id)
          const running = st?.running ?? false
          return (
            <div key={t.id} className="rounded border border-gray-200 bg-white p-4">
              <div className="flex items-center justify-between">
                <div>
                  <span className="font-medium text-gray-900">{t.name}</span>
                  <span className="ml-3 text-xs text-gray-500">{t.mode === 'mirror' ? '镜像 · ' : ''}{t.sourcePath}</span>
                </div>
                <button className={primaryBtnCls} disabled={running} onClick={() => run(t.id)}>
                  立即运行
                </button>
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-x-6 gap-y-1 text-sm text-gray-600">
                <span>
                  状态：<StatusBadge status={running ? 'running' : st?.blocked ? 'blocked' : (st?.lastStatus ?? '')} />
                  {st?.pending && <span className="ml-2 text-xs text-gray-500">已排队</span>}
                </span>
                <span>下次运行：{formatTime(st?.nextRun)}</span>
                <span>上次完成：{formatTime(st?.lastFinished)}</span>
              </div>
              {st?.blocked && !running && (
                <div className="mt-2 flex items-center justify-between gap-3 rounded bg-orange-50 px-3 py-2 text-sm text-orange-800">
                  <span>{st.blockedMessage}</span>
                  <button className={btnCls} onClick={() => confirmRun(t, st.blockedMessage)}>
                    确认执行一次
                  </button>
                </div>
              )}
              {st?.watchDegraded && (
                <div className="mt-2 rounded bg-yellow-50 px-3 py-2 text-xs text-yellow-800">
                  文件监听已降级，改为每 10 分钟扫描一次
                </div>
              )}
              {running && st?.mirrorProgress && (
                <div className="mt-2 rounded bg-blue-50 px-3 py-2 text-xs text-blue-800">
                  已检查 {st.mirrorProgress.checkedFiles} 个文件，传输 {st.mirrorProgress.transferredFiles} 个（
                  {formatBytes(st.mirrorProgress.transferredBytes)}），删除 {st.mirrorProgress.deletes} 个
                </div>
              )}
              {running && st?.progress && (
                <div className="mt-2 rounded bg-blue-50 px-3 py-2 text-xs text-blue-800">
                  <div>
                    已处理 {st.progress.hashedFiles} 个文件，{formatBytes(st.progress.hashedBytes)}（已上传{' '}
                    {formatBytes(st.progress.uploadedBytes)}）
                  </div>
                  <div className="truncate">当前：{st.progress.currentPath}</div>
                </div>
              )}
            </div>
          )
        })}
      </div>
    </>
  )
}
