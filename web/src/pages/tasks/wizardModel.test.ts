import { describe, expect, it } from 'vitest'
import type { Endpoint, Task } from '../../api'
import {
  buildTaskInput,
  defaultTaskName,
  initialWizardState,
  isAdvancedValid,
  isRepoChoiceReady,
  isSourceValid,
  repoChoiceFromLocate,
  stateFromTask,
  type WizardState,
} from './wizardModel'

const endpoints: Endpoint[] = [
  { id: 'e1', name: 'NAS', kind: 'smb', path: 'Public', params: {}, secrets: {} },
  { id: 'e2', name: '云盘', kind: 's3', path: 'b', params: {}, secrets: {} },
]

function backupState(): WizardState {
  return {
    ...initialWizardState(),
    mode: 'backup',
    source: { endpointId: '', path: '/home/me/文档' },
    mirrorTargets: [{ endpointId: 'e2', subPath: 'm' }],
    backupTarget: { endpointId: 'e1', subPath: 'starfilesync-backup' },
    watch: true,
    excludes: ['*.tmp', '', '  node_modules  '],
    retention: { keepLatest: 3, keepHourly: 0, keepDaily: 0, keepWeekly: 0, keepMonthly: 0 },
    name: ' 备份 文档 ',
  }
}

describe('repoChoiceFromLocate', () => {
  it('已登记 → 复用', () => {
    expect(repoChoiceFromLocate({ registered: 'r1', exists: true })).toEqual({ kind: 'reuse', repoId: 'r1' })
  })
  it('检测出错 → 未知且未选择', () => {
    expect(repoChoiceFromLocate({ registered: null, exists: false, error: 'timeout' })).toEqual({
      kind: 'unknown',
      pick: null,
      password: '',
      confirm: '',
    })
  })
  it('已有库未登记 → 连接', () => {
    expect(repoChoiceFromLocate({ registered: null, exists: true })).toEqual({ kind: 'connect', password: '' })
  })
  it('什么都没有 → 创建', () => {
    expect(repoChoiceFromLocate({ registered: null, exists: false })).toEqual({ kind: 'create', password: '', confirm: '' })
  })
})

describe('isRepoChoiceReady', () => {
  it('未知且未选择时不可继续', () => {
    expect(isRepoChoiceReady({ kind: 'unknown', pick: null, password: 'x', confirm: 'x' })).toBe(false)
  })
  it('未知选连接且填了密码可继续', () => {
    expect(isRepoChoiceReady({ kind: 'unknown', pick: 'connect', password: 'x', confirm: '' })).toBe(true)
  })
  it('创建时两次密码须一致', () => {
    expect(isRepoChoiceReady({ kind: 'create', password: 'a', confirm: 'b' })).toBe(false)
    expect(isRepoChoiceReady({ kind: 'create', password: 'a', confirm: 'a' })).toBe(true)
  })
  it('复用无需密码', () => {
    expect(isRepoChoiceReady({ kind: 'reuse', repoId: 'r1' })).toBe(true)
  })
})

describe('buildTaskInput', () => {
  it('备份：带 targetRepoIds 与 retention，不带 mirrorTargets/mirror', () => {
    const got = buildTaskInput(backupState(), 'r1')
    expect(got.mode).toBe('backup')
    expect(got.name).toBe('备份 文档')
    expect(got.targetRepoIds).toEqual(['r1'])
    expect(got.retention).toEqual({ keepLatest: 3, keepHourly: 0, keepDaily: 0, keepWeekly: 0, keepMonthly: 0 })
    expect('mirrorTargets' in got).toBe(false)
    expect('mirror' in got).toBe(false)
    expect(got.excludes).toEqual(['*.tmp', 'node_modules'])
    expect(got.sourceEndpointId).toBe('')
    expect(got.watch).toBe(true)
  })

  it('同一个状态改为镜像：带 mirrorTargets/mirror，不带 targetRepoIds/retention', () => {
    const got = buildTaskInput({ ...backupState(), mode: 'mirror' }, null)
    expect(got.mode).toBe('mirror')
    expect(got.mirrorTargets).toEqual([{ endpointId: 'e2', subPath: 'm' }])
    expect(got.mirror).toEqual({ deleteMinFiles: 50, deleteRatio: 0.1, changeRatio: 0.3, trashDays: 30 })
    expect('targetRepoIds' in got).toBe(false)
    expect('retention' in got).toBe(false)
  })

  it('源为存储位置时 watch 强制为 false', () => {
    const got = buildTaskInput({ ...backupState(), source: { endpointId: 'e1', path: 'docs' } }, 'r1')
    expect(got.sourceEndpointId).toBe('e1')
    expect(got.watch).toBe(false)
  })

  it('镜像子路径去掉首尾空白', () => {
    const got = buildTaskInput({ ...backupState(), mode: 'mirror', mirrorTargets: [{ endpointId: 'e1', subPath: ' a/b ' }] }, null)
    expect(got.mirrorTargets).toEqual([{ endpointId: 'e1', subPath: 'a/b' }])
  })
})

describe('defaultTaskName', () => {
  it('备份：源目录名 → 存储位置名', () => {
    expect(defaultTaskName(backupState(), endpoints)).toBe('备份 文档 → NAS')
  })
  it('镜像：多个目标用顿号连接', () => {
    const s: WizardState = {
      ...backupState(),
      mode: 'mirror',
      mirrorTargets: [
        { endpointId: 'e1', subPath: 'a' },
        { endpointId: 'e2', subPath: 'b' },
      ],
    }
    expect(defaultTaskName(s, endpoints)).toBe('镜像 文档 → NAS、云盘')
  })
  it('源为存储位置根目录时用存储位置名', () => {
    const s: WizardState = { ...backupState(), source: { endpointId: 'e2', path: '' } }
    expect(defaultTaskName(s, endpoints)).toBe('备份 云盘 → NAS')
  })
})

describe('isSourceValid', () => {
  it('本机源须为绝对路径', () => {
    const s = initialWizardState()
    expect(isSourceValid({ ...s, source: { endpointId: '', path: 'rel' } }, false)).toBe(false)
    expect(isSourceValid({ ...s, source: { endpointId: '', path: '/src' } }, false)).toBe(true)
    expect(isSourceValid({ ...s, source: { endpointId: '', path: 'D:\\data' } }, false)).toBe(true)
  })
  it('存储位置源须选定位置，子路径可空', () => {
    const s = initialWizardState()
    expect(isSourceValid({ ...s, source: { endpointId: '', path: '' } }, true)).toBe(false)
    expect(isSourceValid({ ...s, source: { endpointId: 'e1', path: '' } }, true)).toBe(true)
  })
})

describe('stateFromTask', () => {
  it('镜像任务的删除比例与目标原样带入', () => {
    const t: Task = {
      id: 't1',
      name: 'm',
      mode: 'mirror',
      sourceEndpointId: '',
      sourcePath: '/src',
      targetRepoIds: [],
      mirrorTargets: [{ endpointId: 'e1', subPath: 'x' }],
      mirror: { deleteMinFiles: 20, deleteRatio: 0.25, changeRatio: 0.3, trashDays: 7 },
      watch: true,
      schedule: { kind: 'daily', at: '03:00' },
      excludes: ['*.tmp'],
      retention: null,
      enabled: true,
    }
    const s = stateFromTask(t)
    expect(s.mode).toBe('mirror')
    expect(s.mirrorTargets).toEqual([{ endpointId: 'e1', subPath: 'x' }])
    expect(s.mirror).toEqual({ deleteMinFiles: 20, deleteRatio: 0.25, changeRatio: 0.3, trashDays: 7 })
    expect(s.schedule).toEqual({ kind: 'daily', at: '03:00' })
    expect(buildTaskInput(s, null).mirrorTargets).toEqual([{ endpointId: 'e1', subPath: 'x' }])
  })
})

describe('isAdvancedValid', () => {
  const mirror = (m: Partial<WizardState['mirror']>): WizardState => {
    const s = { ...initialWizardState(), mode: 'mirror' as const }
    return { ...s, mirror: { ...s.mirror, ...m } }
  }
  it('默认值合法', () => expect(isAdvancedValid(mirror({}))).toBe(true))
  it('deleteMinFiles < 1 不合法', () => expect(isAdvancedValid(mirror({ deleteMinFiles: 0 }))).toBe(false))
  it('deleteRatio <= 0 不合法', () => expect(isAdvancedValid(mirror({ deleteRatio: 0 }))).toBe(false))
  it('trashDays 超出 0..3650 不合法', () => {
    expect(isAdvancedValid(mirror({ trashDays: -1 }))).toBe(false)
    expect(isAdvancedValid(mirror({ trashDays: 3651 }))).toBe(false)
    expect(isAdvancedValid(mirror({ trashDays: 3650 }))).toBe(true)
  })
  it('备份模式不受镜像参数约束', () => {
    const s = mirror({ deleteMinFiles: 0 })
    expect(isAdvancedValid({ ...s, mode: 'backup' })).toBe(true)
  })
})
