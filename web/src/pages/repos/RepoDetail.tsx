import { useQuery } from '@tanstack/react-query'
import { ArrowLeft } from 'lucide-react'
import { useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { Button, Card, TopBar } from '@star/ui'
import { api } from '../../api'
import { useRepos, useTasks } from '../../lib/queries'
import { ErrorBar } from './ErrorBar'
import { FileBrowser } from './FileBrowser'
import { groupSnapshots } from './groupSnapshots'
import { VersionList } from './VersionList'

/** 备份库详情：左栏按来源分组列版本，右栏浏览所选版本的文件 */
export function RepoDetail() {
  const { id = '' } = useParams()
  const [params, setParams] = useSearchParams()
  const repos = useRepos()
  const tasks = useTasks()
  const [pickedId, setPickedId] = useState('')

  const taskId = params.get('task') ?? ''
  const repo = repos.data?.find((r) => r.id === id)
  const filterTask = tasks.data?.find((t) => t.id === taskId)

  const snaps = useQuery({
    queryKey: ['snapshots', id, taskId],
    queryFn: () => api.listSnapshots(id, taskId || undefined),
    enabled: repo !== undefined && (taskId === '' || filterTask !== undefined),
  })

  // 源路径对应的备份任务名（只看写入本备份库的备份任务）
  const sourceName = (source: string) =>
    tasks.data?.find((t) => t.mode === 'backup' && (t.sourcePaths?.length ? `sources:${t.id}` : t.sourcePath) === source && t.targetRepoIds.includes(id))?.name ??
    (source.startsWith('sources:') ? '其他多来源任务' : undefined)

  const groups = groupSnapshots(snaps.data ?? [], sourceName)
  const all = groups.flatMap((g) => g.snaps)
  // 默认选最新版本；手动选的版本被过滤掉后也回退到最新
  const selected = all.find((s) => s.id === pickedId) ?? all.reduce<(typeof all)[number] | undefined>(
    (best, s) => (!best || Date.parse(s.startTime) > Date.parse(best.startTime) ? s : best),
    undefined,
  )

  if (repos.isPending) return <p className="text-sm text-muted">加载中…</p>
  const taskMissing = taskId !== '' && !tasks.isPending && !tasks.error && filterTask === undefined
  const loadError = repos.error ?? tasks.error ?? snaps.error
  if (!repo) {
    return (
      <div className="flex flex-col gap-3">
        <TopBar title="备份库" />
        <ErrorBar message={loadError?.message} />
        <p className="text-sm text-muted">备份库不存在或已被删除</p>
        <div>
          <Button size="sm" asChild>
            <Link to="/repos">返回备份库</Link>
          </Button>
        </div>
      </div>
    )
  }

  return (
    <div className="flex flex-col gap-4">
      <TopBar title={repo.name} />
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" size="sm" className="-ml-3" asChild>
          <Link to="/repos">
            <ArrowLeft className="size-4" />
            备份库
          </Link>
        </Button>
        {taskId !== '' && (
          <span className="flex items-center gap-2 text-sm text-muted">
            仅显示任务「{filterTask?.name ?? taskId}」的版本
            <Button size="sm" onClick={() => setParams({}, { replace: true })}>
              显示全部
            </Button>
          </span>
        )}
      </div>
      <ErrorBar message={loadError?.message} />
      {taskMissing ? (
        <Card className="p-8 text-center text-sm text-muted">任务不存在或已删除</Card>
      ) : !snaps.isPending && all.length === 0 ? (
        <Card className="p-8 text-center text-sm text-muted">暂无版本</Card>
      ) : (
        // 窄屏上下排列，宽屏左右分栏
        <div className="grid gap-4 lg:grid-cols-[18rem_minmax(0,1fr)]">
          <Card className="max-h-[70vh] overflow-y-auto p-2">
            <VersionList groups={groups} selectedId={selected?.id ?? ''} onSelect={(s) => setPickedId(s.id)} />
          </Card>
          <div className="min-w-0">
            {selected && <FileBrowser key={selected.id} repoId={id} snap={selected} />}
          </div>
        </div>
      )}
    </div>
  )
}
