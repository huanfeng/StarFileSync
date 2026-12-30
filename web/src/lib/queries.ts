import { useQuery } from '@tanstack/react-query'
import { api } from '../api'

/** 所有 query key 集中在这里；变更后用 queryClient.invalidateQueries({ queryKey: qk.xxx }) 刷新 */
export const qk = {
  endpoints: ['endpoints'] as const,
  repos: ['repos'] as const,
  tasks: ['tasks'] as const,
  status: ['status'] as const,
  pause: ['pause'] as const,
  runs: (limit: number, offset: number) => ['runs', limit, offset] as const,
  runsAll: ['runs'] as const,
  notifyChannels: ['notifyChannels'] as const,
  info: ['info'] as const,
}

export function useEndpoints() {
  return useQuery({ queryKey: qk.endpoints, queryFn: api.listEndpoints })
}

export function useRepos() {
  return useQuery({
    queryKey: qk.repos,
    queryFn: api.listRepos,
    // 校验或维护进行中时轮询，结束后自动更新结果
    refetchInterval: (q) => (q.state.data?.some((r) => r.busy) ? 3000 : false),
  })
}

export function useTasks() {
  return useQuery({ queryKey: qk.tasks, queryFn: api.listTasks })
}

/** 任务运行状态，每 2 秒轮询 */
export function useStatus() {
  return useQuery({ queryKey: qk.status, queryFn: api.status, refetchInterval: 2000 })
}

/** 全局暂停自动运行状态；托盘可能改它，所以也轮询 */
export function usePause() {
  return useQuery({ queryKey: qk.pause, queryFn: api.getPause, refetchInterval: 5000 })
}

export function useRuns(limit: number, offset: number) {
  return useQuery({ queryKey: qk.runs(limit, offset), queryFn: () => api.listRuns(limit, offset) })
}

export function useNotifyChannels() {
  return useQuery({ queryKey: qk.notifyChannels, queryFn: api.listNotifyChannels })
}

/** 版本号、节点名等只读信息；基本不变，不轮询 */
export function useInfo() {
  return useQuery({ queryKey: qk.info, queryFn: api.info, staleTime: Infinity })
}
