import { Fragment, useState } from 'react'
import { Button, Card, TopBar } from '@star/ui'
import type { Run } from '../api'
import { formatBytes, formatTime } from '../components/format'
import { StatusBadge } from '../components/StatusBadge'
import { useEndpoints, useRepos, useRuns, useTasks } from '../lib/queries'

const PAGE = 50

export function Runs() {
  const [offset, setOffset] = useState(0)
  const [open, setOpen] = useState<number | null>(null)
  const runs = useRuns(PAGE, offset)
  const tasks = useTasks()
  const repos = useRepos()
  const endpoints = useEndpoints()

  const list = runs.data ?? []
  const taskName = (id: string) => tasks.data?.find((t) => t.id === id)?.name ?? id
  // 目标列：备份库名 / 存储位置名；对象已被删除时回退显示 id 前 8 位
  const targetName = (r: Run) => {
    const hit =
      r.targetKind === 'endpoint'
        ? endpoints.data?.find((e) => e.id === r.repoId)
        : repos.data?.find((x) => x.id === r.repoId)
    return hit?.name ?? r.repoId.slice(0, 8)
  }
  const expandable = (r: Run) => r.status === 'partial' || r.status === 'failed' || r.status === 'blocked'
  const loadError = runs.error ?? tasks.error

  return (
    <div className="flex flex-col gap-4">
      <TopBar title="运行记录" />
      {loadError && (
        <div role="alert" className="rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
          加载失败：{loadError.message}
        </div>
      )}
      <Card className="overflow-x-auto">
        <table className="w-full whitespace-nowrap text-sm">
          <thead className="border-b border-border text-left text-xs text-muted">
            <tr>
              {['任务', '目标', '状态', '开始', '结束', '文件', '大小', '错误'].map((h) => (
                <th key={h} className="px-3 py-2 font-medium">
                  {h}
                </th>
              ))}
              <th className="px-3 py-2" />
            </tr>
          </thead>
          <tbody>
            {list.map((r) => (
              <Fragment key={r.id}>
                <tr className="border-b border-border last:border-0 hover:bg-surface-hover">
                  <td className="px-3 py-2 font-medium">{taskName(r.taskId)}</td>
                  <td className="px-3 py-2">{targetName(r)}</td>
                  <td className="px-3 py-2">
                    <StatusBadge status={r.status} />
                  </td>
                  <td className="px-3 py-2">{formatTime(r.startedAt)}</td>
                  <td className="px-3 py-2">{formatTime(r.finishedAt)}</td>
                  <td className="px-3 py-2">{r.files}</td>
                  <td className="px-3 py-2">{formatBytes(r.bytes)}</td>
                  <td className="px-3 py-2">{r.errorCount}</td>
                  <td className="px-3 py-2 text-right">
                    {expandable(r) && (
                      <Button size="sm" variant="ghost" onClick={() => setOpen(open === r.id ? null : r.id)}>
                        {open === r.id ? '收起' : '详情'}
                      </Button>
                    )}
                  </td>
                </tr>
                {open === r.id && (
                  <tr className="border-b border-border bg-surface-2">
                    <td colSpan={9} className="px-3 py-2 whitespace-normal">
                      {r.message && <p className="mb-2 whitespace-pre-wrap">{r.message}</p>}
                      {r.failedPaths.length > 0 && (
                        <ul className="list-disc pl-5 font-mono text-xs text-muted">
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
            {!runs.isPending && list.length === 0 && (
              <tr>
                <td colSpan={9} className="px-3 py-6 text-center text-muted">
                  暂无运行记录
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </Card>
      <div className="flex items-center gap-2">
        <Button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
          上一页
        </Button>
        <Button disabled={list.length < PAGE} onClick={() => setOffset(offset + PAGE)}>
          下一页
        </Button>
      </div>
    </div>
  )
}
