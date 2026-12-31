export type EndpointKind = 'local' | 's3' | 'webdav' | 'smb' | 'sftp'

export interface Endpoint {
  id: string
  name: string
  kind: EndpointKind
  path: string
  params: Record<string, string>
  secrets: Record<string, string>
}
export type EndpointInput = Omit<Endpoint, 'id'>
/** 未保存的存储位置配置；编辑时带 id，秘密值为 ****** 表示沿用已存的值 */
export type EndpointDraft = EndpointInput & { id?: string }

/** 连接测试结果。hostKey 仅 SFTP：尚未确认服务器密钥，或密钥与已确认的不符（changed） */
export interface ProbeResult {
  ok: boolean
  error: string
  note?: string
  hostKey?: { key: string; fingerprint: string; changed: boolean }
}

/** 目录浏览结果：只含目录。出错时 error 非空；路径不存在时 notFound=true */
export interface DirListing {
  path: string
  entries: { name: string; dir: true }[]
  truncated?: boolean
  notFound?: boolean
  error?: string
}

export interface Repo {
  id: string
  name: string
  endpointId: string
  subPath: string
  maintainer: boolean
  createdAt: string
  /** 仓库全局保留策略不是永久保留（如 kopia CLI 创建的仓库） */
  retentionWarning: boolean
  /** 最近一次完整性校验；从未校验过为 null */
  lastVerify?: { at: string; ok: boolean; message: string } | null
  /** 正在维护或校验 */
  busy?: boolean
}
export interface RepoInput {
  name: string
  endpointId: string
  subPath: string
  password: string
  mode: 'create' | 'connect'
}

export interface Schedule {
  kind: 'manual' | 'interval' | 'daily' | 'weekly' | 'cron'
  at?: string
  weekday?: number
  hours?: number
  cron?: string
}
export interface Retention {
  keepLatest: number
  keepHourly: number
  keepDaily: number
  keepWeekly: number
  keepMonthly: number
}
export interface MirrorTarget {
  endpointId: string
  subPath: string
}
export interface MirrorOptions {
  deleteMinFiles: number
  deleteRatio: number
  /** 改写防护比例；1 = 关闭 */
  changeRatio: number
  trashDays: number
}
export interface Task {
  id: string
  name: string
  mode: 'backup' | 'mirror'
  /** 空 = 本机源 */
  sourceEndpointId: string
  sourcePath: string
  /** 非空 = 多来源任务（本机目录或文件），此时 sourcePath 为空 */
  sourcePaths?: string[]
  targetRepoIds: string[]
  mirrorTargets: MirrorTarget[]
  mirror: MirrorOptions
  watch: boolean
  schedule: Schedule
  excludes: string[]
  retention: Retention | null
  enabled: boolean
}
/** 备份任务不带 mirrorTargets/mirror，镜像任务不带 targetRepoIds/retention（服务端拒绝） */
export type TaskInput = Omit<Task, 'id' | 'targetRepoIds' | 'mirrorTargets' | 'mirror' | 'retention' | 'sourceEndpointId'> & {
  sourceEndpointId?: string
  targetRepoIds?: string[]
  mirrorTargets?: MirrorTarget[]
  mirror?: MirrorOptions
  retention?: Retention | null
}

export interface TaskStatus {
  taskId: string
  running: boolean
  pending: boolean
  nextRun: string | null
  progress: null | { hashedFiles: number; hashedBytes: number; uploadedBytes: number; currentPath: string }
  lastStatus: string
  lastFinished: string | null
  blocked: boolean
  blockedMessage: string
  watchDegraded: boolean
  lastMessage: string
  mirrorProgress: null | { checkedFiles: number; transferredFiles: number; transferredBytes: number; deletes: number }
}
export interface Run {
  id: number
  taskId: string
  repoId: string
  targetKind: 'repo' | 'endpoint'
  status: string
  startedAt: string
  finishedAt: string | null
  files: number
  bytes: number
  errorCount: number
  message: string
  failedPaths: string[]
  snapshotId: string
}
export interface Snapshot {
  id: string
  source: string
  startTime: string
  endTime: string
  files: number
  bytes: number
  partial: boolean
}
export interface DirEntry {
  name: string
  dir: boolean
  size: number
  modTime: string
  /** Unix 权限位等（Go fs.FileMode 的数值） */
  mode: number
}
export interface LsResult {
  entries: DirEntry[]
  total: number
}
export interface RestoreResult {
  ok: boolean
  files: number
  dirs: number
  bytes: number
}

export interface FileEntry {
  path: string
  name: string
  size: number
  modTime: string | null
  isDir: boolean
}
/** 存储位置下一层目录的内容；连接失败时 error 非空 */
export interface FileListing {
  path: string
  entries: FileEntry[]
  truncated: boolean
  notFound?: boolean
  error?: string
}
export interface TrashRestoreInput {
  endpointId: string
  subPath: string
  day: string
  path: string
  /** 空 = 还原到任务的源目录 */
  destDir: string
  overwrite: boolean
}
export interface TrashRestoreResult {
  files: number
  bytes: number
  skipped: number
  failed: number
  firstError: string
}

export interface NotifyChannel {
  id: string
  name: string
  kind: 'feishu' | 'webhook'
  url: string
  secret: string
  mode: 'every' | 'throttle' | 'digest'
  throttleMinutes: number
  digestAt: string
  notifyRecovery: boolean
  enabled: boolean
}
export type NotifyChannelInput = Omit<NotifyChannel, 'id'>

export interface AppInfo {
  version: string
  nodeName: string
  dataDir: string
  inDocker: boolean
  goVersion: string
}

export interface AppSettings {
  nodeName: string
}

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

// 401 时调用；默认跳转到登录页。
let onUnauthorized: () => void = () => {
  if (location.pathname !== '/login' && location.pathname !== '/setup') {
    location.assign('/login')
  }
}
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function request<T>(method: string, url: string, body?: unknown, opts?: { text?: boolean }): Promise<T> {
  const res = await fetch(url, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
  })
  if (!res.ok) {
    let msg = res.statusText
    try {
      const j = await res.json()
      if (j?.error) msg = j.error
    } catch {
      /* 非 JSON 错误体，沿用 statusText */
    }
    // 登录/初始化接口自己的 401 是「密码错」，不触发跳转
    if (res.status === 401 && url !== '/api/login' && url !== '/api/setup') onUnauthorized()
    throw new ApiError(res.status, msg)
  }
  if (res.status === 204) return undefined as T
  return (opts?.text ? res.text() : res.json()) as Promise<T>
}

export const api = {
  setupStatus: () => request<{ needsSetup: boolean }>('GET', '/api/setup/status'),
  setup: (password: string) => request<{ ok: boolean }>('POST', '/api/setup', { password }),
  login: (password: string, remember = false) => request<{ ok: boolean }>('POST', '/api/login', { password, remember }),
  logout: () => request<void>('POST', '/api/logout'),

  info: () => request<AppInfo>('GET', '/api/info'),
  getSettings: () => request<AppSettings>('GET', '/api/settings'),
  putSettings: (s: AppSettings) => request<AppSettings>('PUT', '/api/settings', s),
  changePassword: (oldPassword: string, newPassword: string) =>
    request<{ ok: boolean }>('POST', '/api/settings/password', { old: oldPassword, new: newPassword }),

  listEndpoints: () => request<Endpoint[]>('GET', '/api/endpoints'),
  createEndpoint: (e: EndpointInput) => request<Endpoint>('POST', '/api/endpoints', e),
  updateEndpoint: (id: string, e: EndpointInput) => request<Endpoint>('PUT', `/api/endpoints/${id}`, e),
  deleteEndpoint: (id: string) => request<void>('DELETE', `/api/endpoints/${id}`),
  probeEndpoint: (id: string) =>
    request<ProbeResult>('POST', `/api/endpoints/${id}/probe`),
  testEndpoint: (d: EndpointDraft) =>
    request<ProbeResult>('POST', '/api/endpoints/test', d),
  browseEndpoint: (b: { endpoint?: EndpointDraft; endpointId?: string; path: string }) =>
    request<DirListing>('POST', '/api/endpoints/browse', b),
  browseLocal: (path: string) => request<DirListing>('GET', `/api/fs/local?path=${encodeURIComponent(path)}`),

  listRepos: () => request<Repo[]>('GET', '/api/repos'),
  createRepo: (r: RepoInput) => request<Repo>('POST', '/api/repos', r),
  locateRepo: (endpointId: string, subPath: string) =>
    request<{ registered: string | null; exists: boolean; error?: string }>(
      'GET',
      `/api/repos/locate?endpointId=${encodeURIComponent(endpointId)}&subPath=${encodeURIComponent(subPath)}`,
    ),
  deleteRepo: (id: string) => request<void>('DELETE', `/api/repos/${id}`),
  verifyRepo: (id: string) => request<{ ok: boolean }>('POST', `/api/repos/${id}/verify`),
  repoRecovery: (id: string) => request<string>('GET', `/api/repos/${id}/recovery`, undefined, { text: true }),

  listTasks: () => request<Task[]>('GET', '/api/tasks'),
  createTask: (t: TaskInput) => request<Task>('POST', '/api/tasks', t),
  updateTask: (id: string, t: TaskInput) => request<Task>('PUT', `/api/tasks/${id}`, t),
  deleteTask: (id: string) => request<void>('DELETE', `/api/tasks/${id}`),
  runTask: (id: string) => request<{ ok: boolean }>('POST', `/api/tasks/${id}/run`),
  confirmTask: (id: string) => request<{ ok: boolean }>('POST', `/api/tasks/${id}/confirm`),
  cancelTask: (id: string) => request<{ ok: boolean }>('POST', `/api/tasks/${id}/cancel`),

  listEndpointFiles: (id: string, path: string) =>
    request<FileListing>('GET', `/api/endpoints/${id}/files?path=${encodeURIComponent(path)}`),
  restoreTrash: (taskId: string, body: TrashRestoreInput) =>
    request<TrashRestoreResult>('POST', `/api/tasks/${taskId}/trash/restore`, body),

  listNotifyChannels: () => request<NotifyChannel[]>('GET', '/api/notify/channels'),
  createNotifyChannel: (c: NotifyChannelInput) => request<NotifyChannel>('POST', '/api/notify/channels', c),
  updateNotifyChannel: (id: string, c: NotifyChannelInput) =>
    request<NotifyChannel>('PUT', `/api/notify/channels/${id}`, c),
  deleteNotifyChannel: (id: string) => request<void>('DELETE', `/api/notify/channels/${id}`),
  testNotifyChannel: (id: string) =>
    request<{ ok: boolean; error: string }>('POST', `/api/notify/channels/${id}/test`),

  getPause: () => request<{ paused: boolean }>('GET', '/api/pause'),
  setPause: (paused: boolean) => request<{ paused: boolean }>('PUT', '/api/pause', { paused }),
  runAll: () => request<{ ok: boolean; count: number }>('POST', '/api/tasks/run-all'),

  status: () => request<TaskStatus[]>('GET', '/api/status'),
  listRuns: (limit: number, offset: number) => request<Run[]>('GET', `/api/runs?limit=${limit}&offset=${offset}`),
  listSnapshots: (repoId: string, taskId?: string) =>
    request<Snapshot[]>(
      'GET',
      `/api/repos/${repoId}/snapshots${taskId ? `?task=${encodeURIComponent(taskId)}` : ''}`,
    ),
  lsSnapshot: (repoId: string, snap: string, path: string, offset: number, limit: number) =>
    request<LsResult>(
      'GET',
      `/api/repos/${repoId}/snapshots/${snap}/ls?path=${encodeURIComponent(path)}&offset=${offset}&limit=${limit}`,
    ),
  restore: (repoId: string, snap: string, body: { path: string; destDir: string; overwrite: boolean }) =>
    request<RestoreResult>('POST', `/api/repos/${repoId}/snapshots/${snap}/restore`, body),
}

export const fileUrl = (repoId: string, snap: string, path: string) =>
  `/api/repos/${repoId}/snapshots/${snap}/file?path=${encodeURIComponent(path)}`
export const zipUrl = (repoId: string, snap: string, path: string) =>
  `/api/repos/${repoId}/snapshots/${snap}/zip?path=${encodeURIComponent(path)}`
