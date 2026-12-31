import type { Endpoint, MirrorOptions, Retention, Schedule, Task, TaskInput } from '../../api'
import { kindLabels } from '../../lib/endpointKinds'

/** 备份库的处理方式（向导第 3 步，备份模式） */
export type RepoChoice =
  | { kind: 'reuse'; repoId: string }
  | { kind: 'connect'; password: string }
  | { kind: 'create'; password: string; confirm: string }
  /** 检测失败：由用户自己选创建还是连接，不默认任何一种 */
  | { kind: 'unknown'; pick: 'connect' | 'create' | null; password: string; confirm: string }

/**
 * 向导与编辑页共用的表单状态。两种模式的字段同时保留，
 * 来回切换模式不丢内容；提交时由 buildTaskInput 只取当前模式的字段。
 */
export interface WizardState {
  mode: 'backup' | 'mirror'
  /** endpointId 为空 = 本机 */
  source: { endpointId: string; path: string }
  /** 非 null = 「多个来源」（仅备份、本机）：每项是一个目录或文件，含空行，提交时过滤 */
  sourcePaths: string[] | null
  mirrorTargets: { endpointId: string; subPath: string }[]
  backupTarget: { endpointId: string; subPath: string }
  repo: RepoChoice
  schedule: Schedule
  watch: boolean
  /** 按行保存（含空行，便于在文本框里编辑），提交时过滤 */
  excludes: string[]
  mirror: MirrorOptions
  /** null = 不另设保留策略（永久保留） */
  retention: Retention | null
  name: string
}

export const defaultBackupSubPath = 'starfilesync-backup'

export const defaultMirrorOptions: MirrorOptions = { deleteMinFiles: 50, deleteRatio: 0.1, changeRatio: 0.3, trashDays: 30 }

export const defaultRetention: Retention = { keepLatest: 10, keepHourly: 24, keepDaily: 7, keepWeekly: 4, keepMonthly: 12 }

export function initialWizardState(): WizardState {
  return {
    mode: 'backup',
    source: { endpointId: '', path: '' },
    sourcePaths: null,
    mirrorTargets: [{ endpointId: '', subPath: '' }],
    backupTarget: { endpointId: '', subPath: defaultBackupSubPath },
    repo: { kind: 'unknown', pick: null, password: '', confirm: '' },
    schedule: { kind: 'manual' },
    watch: false,
    excludes: [],
    mirror: { ...defaultMirrorOptions },
    retention: null,
    name: '',
  }
}

/** 编辑页：由已保存的任务得到表单状态（备份库选择不在这里处理） */
export function stateFromTask(t: Task): WizardState {
  const base = initialWizardState()
  return {
    ...base,
    mode: t.mode,
    source: { endpointId: t.sourceEndpointId, path: t.sourcePath },
    sourcePaths: t.sourcePaths?.length ? [...t.sourcePaths] : null,
    mirrorTargets: t.mirrorTargets?.length ? t.mirrorTargets.map((m) => ({ ...m })) : base.mirrorTargets,
    schedule: t.schedule,
    watch: t.watch,
    excludes: [...(t.excludes ?? [])],
    mirror: t.mirror ? { ...t.mirror } : base.mirror,
    retention: t.retention ? { ...t.retention } : null,
    name: t.name,
  }
}

export function repoChoiceFromLocate(r: { registered: string | null; exists: boolean; error?: string }): RepoChoice {
  if (r.registered) return { kind: 'reuse', repoId: r.registered }
  if (r.error) return { kind: 'unknown', pick: null, password: '', confirm: '' }
  if (r.exists) return { kind: 'connect', password: '' }
  return { kind: 'create', password: '', confirm: '' }
}

/** 提交时实际要对 POST /api/repos 使用的 mode；复用或未选择时为 null */
export function repoMode(c: RepoChoice): 'create' | 'connect' | null {
  switch (c.kind) {
    case 'reuse':
      return null
    case 'connect':
    case 'create':
      return c.kind
    case 'unknown':
      return c.pick
  }
}

export function isRepoChoiceReady(c: RepoChoice): boolean {
  if (c.kind === 'reuse') return true
  const mode = repoMode(c)
  if (mode === null || c.password === '') return false
  if (mode === 'create') return 'confirm' in c && c.confirm === c.password
  return true
}

function isAbsolutePath(p: string): boolean {
  return p.startsWith('/') || /^[A-Za-z]:[\\/]/.test(p)
}

/** 当前模式下实际生效的多来源列表（已去空行）；不是多来源时为 null */
export function multiSources(s: WizardState): string[] | null {
  if (s.mode !== 'backup' || s.sourcePaths === null) return null
  return s.sourcePaths.map((p) => p.trim()).filter(Boolean)
}

/** remote：界面上选的是「存储位置」而不是「本机」 */
export function isSourceValid(s: WizardState, remote: boolean): boolean {
  const multi = multiSources(s)
  if (multi) return multi.length > 0 && multi.every(isAbsolutePath)
  if (remote) return s.source.endpointId !== ''
  return isAbsolutePath(s.source.path.trim())
}

/** 高级选项里镜像参数的校验错误（备份模式没有约束）；全部合法时各项为 undefined */
export function advancedErrors(s: WizardState): { deleteMinFiles?: string; deleteRatio?: string; changeRatio?: string; trashDays?: string } {
  if (s.mode !== 'mirror') return {}
  const m = s.mirror
  const e: { deleteMinFiles?: string; deleteRatio?: string; changeRatio?: string; trashDays?: string } = {}
  if (!(m.deleteMinFiles >= 1)) e.deleteMinFiles = '至少为 1'
  if (!(m.deleteRatio > 0)) e.deleteRatio = '须大于 0'
  if (!(m.changeRatio > 0 && m.changeRatio <= 1)) e.changeRatio = '须大于 0 且不超过 100'
  if (!(m.trashDays >= 0 && m.trashDays <= 3650)) e.trashDays = '须在 0 到 3650 之间'
  return e
}

export function isAdvancedValid(s: WizardState): boolean {
  return Object.keys(advancedErrors(s)).length === 0
}

export function isMirrorTargetsValid(s: WizardState): boolean {
  return s.mirrorTargets.length > 0 && s.mirrorTargets.every((t) => t.endpointId !== '')
}

export function isScheduleValid(s: Schedule): boolean {
  switch (s.kind) {
    case 'interval':
      return (s.hours ?? 0) >= 1
    case 'cron':
      return (s.cron ?? '').trim() !== ''
    case 'daily':
    case 'weekly':
      return /^\d{2}:\d{2}$/.test(s.at ?? '')
    default:
      return true
  }
}

export function buildTaskInput(s: WizardState, repoId: string | null): TaskInput {
  const multi = multiSources(s)
  const local = s.source.endpointId === ''
  const input: TaskInput = {
    name: s.name.trim(),
    mode: s.mode,
    sourceEndpointId: s.source.endpointId,
    sourcePath: s.source.path.trim(),
    // 远端源与多来源不支持监听
    watch: local && !multi && s.watch,
    schedule: s.schedule,
    excludes: s.excludes.map((l) => l.trim()).filter(Boolean),
    enabled: true,
  }
  if (multi) {
    input.sourceEndpointId = ''
    input.sourcePath = ''
    input.sourcePaths = multi
  }
  if (s.mode === 'mirror') {
    input.mirrorTargets = s.mirrorTargets.map((t) => ({ endpointId: t.endpointId, subPath: t.subPath.trim() }))
    input.mirror = { ...s.mirror }
  } else {
    input.targetRepoIds = repoId ? [repoId] : []
    input.retention = s.retention
  }
  return input
}

function baseName(p: string): string {
  const segs = p.split(/[\\/]/).filter(Boolean)
  return segs[segs.length - 1] ?? ''
}

/** 多来源的简短说明：一项直接显示，多项为「文档 等 3 项」 */
export function sourcesText(paths: string[], show: (p: string) => string = (p) => p): string {
  const first = show(paths[0]) || paths[0]
  return paths.length === 1 ? first : `${first} 等 ${paths.length} 项`
}

/** 例如「备份 文档 → NAS」 */
export function defaultTaskName(s: WizardState, endpoints: Endpoint[]): string {
  const epName = (id: string) => endpoints.find((e) => e.id === id)?.name ?? ''
  const multi = multiSources(s)
  const src = (multi?.length ? sourcesText(multi, baseName) : '') || baseName(s.source.path) || (s.source.endpointId ? epName(s.source.endpointId) : '') || '/'
  const targetIds = s.mode === 'mirror' ? s.mirrorTargets.map((t) => t.endpointId) : [s.backupTarget.endpointId]
  const targets = [...new Set(targetIds.map(epName).filter(Boolean))].join('、')
  const label = s.mode === 'mirror' ? '镜像' : '备份'
  return targets ? `${label} ${src} → ${targets}` : `${label} ${src}`
}

const weekdays = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

export function describeSchedule(s: Schedule): string {
  switch (s.kind) {
    case 'daily':
      return `每天 ${s.at}`
    case 'weekly':
      return `每${weekdays[s.weekday ?? 0]} ${s.at}`
    case 'interval':
      return `每 ${s.hours} 小时`
    case 'cron':
      return `cron: ${s.cron}`
    default:
      return '手动'
  }
}

/** 存储位置的简短说明，如「NAS（SMB）」 */
export function endpointLabel(endpoints: Endpoint[], id: string): string {
  const e = endpoints.find((x) => x.id === id)
  return e ? `${e.name}（${kindLabels[e.kind]}）` : id || '（未选择）'
}
