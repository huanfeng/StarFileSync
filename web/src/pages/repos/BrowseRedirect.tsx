import { Navigate, useSearchParams } from 'react-router-dom'
import { useTasks } from '../../lib/queries'

/** 旧 /browse 地址兼容：带 ?task= 跳到该任务第一个备份库的详情，否则回备份库列表 */
export function BrowseRedirect() {
  const [params] = useSearchParams()
  const taskId = params.get('task') ?? ''
  const tasks = useTasks()

  if (taskId === '') return <Navigate to="/repos" replace />
  if (tasks.isPending) return null
  const repoId = tasks.data?.find((t) => t.id === taskId)?.targetRepoIds[0]
  if (!repoId) return <Navigate to="/repos" replace />
  return <Navigate to={`/repos/${encodeURIComponent(repoId)}?task=${encodeURIComponent(taskId)}`} replace />
}
