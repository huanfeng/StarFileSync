import { Fragment, useEffect, useState } from 'react'
import { api, type Run, type Task } from '../api'
import { formatBytes, formatTime } from '../components/format'
import { StatusBadge } from '../components/StatusBadge'
import { btnCls, ErrorBox, PageHeader } from '../components/ui'

const PAGE = 50

export function Runs() {
  const [runs, setRuns] = useState<Run[]>([])
  const [tasks, setTasks] = useState<Task[]>([])
  const [offset, setOffset] = useState(0)
  const [open, setOpen] = useState<number | null>(null)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    api.listTasks().then(setTasks).catch((e) => setErr(e.message))
  }, [])
  useEffect(() => {
    api.listRuns(PAGE, offset).then(setRuns).catch((e) => setErr(e.message))
  }, [offset])

  const taskName = (id: string) => tasks.find((t) => t.id === id)?.name ?? id
  const expandable = (r: Run) => r.status === 'partial' || r.status === 'failed' || r.status === 'blocked'

  return (
    <>
      <PageHeader title="运行记录" />
      <ErrorBox message={err} />
      <table className="w-full rounded border border-gray-200 bg-white text-left text-sm">
        <thead className="bg-gray-50 text-gray-600">
          <tr>
            <th className="px-3 py-2">任务</th>
            <th className="px-3 py-2">目标</th>
            <th className="px-3 py-2">状态</th>
            <th className="px-3 py-2">开始</th>
            <th className="px-3 py-2">结束</th>
            <th className="px-3 py-2">文件</th>
            <th className="px-3 py-2">大小</th>
            <th className="px-3 py-2">错误</th>
            <th className="px-3 py-2" />
          </tr>
        </thead>
        <tbody>
          {runs.map((r) => (
            <Fragment key={r.id}>
              <tr className="border-t border-gray-100">
                <td className="px-3 py-2">{taskName(r.taskId)}</td>
                <td className="px-3 py-2">{r.targetKind === 'endpoint' ? '端点' : '仓库'}</td>
                <td className="px-3 py-2">
                  <StatusBadge status={r.status} />
                </td>
                <td className="px-3 py-2">{formatTime(r.startedAt)}</td>
                <td className="px-3 py-2">{formatTime(r.finishedAt)}</td>
                <td className="px-3 py-2">{r.files}</td>
                <td className="px-3 py-2">{formatBytes(r.bytes)}</td>
                <td className="px-3 py-2">{r.errorCount}</td>
                <td className="px-3 py-2">
                  {expandable(r) && (
                    <button className="text-blue-600 hover:underline" onClick={() => setOpen(open === r.id ? null : r.id)}>
                      {open === r.id ? '收起' : '详情'}
                    </button>
                  )}
                </td>
              </tr>
              {open === r.id && (
                <tr className="bg-gray-50">
                  <td colSpan={9} className="px-3 py-2 text-sm">
                    {r.message && <p className="mb-2 whitespace-pre-wrap text-gray-700">{r.message}</p>}
                    {r.failedPaths.length > 0 && (
                      <ul className="list-disc pl-5 font-mono text-xs text-gray-600">
                        {r.failedPaths.map((p) => (
                          <li key={p}>{p}</li>
                        ))}
                      </ul>
                    )}
                  </td>
                </tr>
              )}
            </Fragment>
          ))}
          {runs.length === 0 && (
            <tr>
              <td colSpan={9} className="px-3 py-4 text-gray-500">
                暂无运行记录
              </td>
            </tr>
          )}
        </tbody>
      </table>
      <div className="mt-3 flex items-center gap-2">
        <button className={btnCls} disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
          上一页
        </button>
        <button className={btnCls} disabled={runs.length < PAGE} onClick={() => setOffset(offset + PAGE)}>
          下一页
        </button>
      </div>
    </>
  )
}
