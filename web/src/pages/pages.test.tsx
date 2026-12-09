import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api'
import { Browse } from './Browse'
import { Overview } from './Overview'
import { Repos } from './Repos'
import { Runs } from './Runs'

afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
})

const task = {
  id: 't1',
  name: '文档备份',
  mode: 'backup' as const,
  sourceEndpointId: '',
  sourcePath: '/src',
  targetRepoIds: ['r1'],
  mirrorTargets: [],
  mirror: { deleteMinFiles: 50, deleteRatio: 0.1, trashDays: 0 },
  watch: false,
  schedule: { kind: 'manual' as const },
  excludes: [],
  retention: null,
  enabled: true,
}

const idle = { blocked: false, blockedMessage: '', watchDegraded: false, mirrorProgress: null }

describe('Overview', () => {
  it('运行中显示进度并每 2 秒轮询', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    const status = vi.spyOn(api, 'status').mockResolvedValue([
      {
        taskId: 't1',
        running: true,
        pending: false,
        nextRun: null,
        progress: { hashedFiles: 12, hashedBytes: 2048, uploadedBytes: 1024, currentPath: '/src/a.txt' },
        lastStatus: '',
        lastFinished: null,
        ...idle,
      },
    ])
    vi.useFakeTimers({ shouldAdvanceTime: true })
    render(<Overview />)
    expect(await screen.findByText(/已处理 12 个文件/)).toBeInTheDocument()
    expect(screen.getByText(/\/src\/a\.txt/, { selector: 'div' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '立即运行' })).toBeDisabled()
    const n = status.mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100)
    })
    expect(status.mock.calls.length).toBeGreaterThan(n)
  })
})

describe('Overview blocked', () => {
  const blockedStatus = {
    taskId: 't1', running: false, pending: false, nextRun: null, progress: null,
    lastStatus: 'blocked', lastFinished: null, ...idle, blocked: true, blockedMessage: '将删除 80 个文件',
  }
  it('blocked 显示待确认和原因，确认后调用 confirm', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([blockedStatus])
    const confirmTask = vi.spyOn(api, 'confirmTask').mockResolvedValue({ ok: true })
    const dlg = vi.spyOn(window, 'confirm').mockReturnValue(true)
    render(<Overview />)
    expect(await screen.findByText('待确认')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '确认执行一次' }))
    expect(dlg).toHaveBeenCalledWith('将跳过一次防护直接执行：将删除 80 个文件。确定？')
    expect(confirmTask).toHaveBeenCalledWith('t1')
  })
  it('取消确认对话框不调用 confirm', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([blockedStatus])
    const confirmTask = vi.spyOn(api, 'confirmTask').mockResolvedValue({ ok: true })
    vi.spyOn(window, 'confirm').mockReturnValue(false)
    render(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '确认执行一次' }))
    expect(confirmTask).not.toHaveBeenCalled()
  })
  it('监听降级时显示提示', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([{ ...blockedStatus, blocked: false, lastStatus: '', watchDegraded: true }])
    render(<Overview />)
    expect(await screen.findByText(/文件监听已降级/)).toBeInTheDocument()
  })
})

describe('Runs', () => {
  it('partial 行可展开查看 FailedPaths', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'listRuns').mockResolvedValue([
      {
        id: 1,
        taskId: 't1',
        repoId: 'r1',
        targetKind: 'repo' as const,
        status: 'partial',
        startedAt: '2026-01-01T00:00:00Z',
        finishedAt: '2026-01-01T00:01:00Z',
        files: 3,
        bytes: 100,
        errorCount: 1,
        message: '有文件读取失败',
        failedPaths: ['/src/bad.bin'],
        snapshotId: 's1',
      },
    ])
    render(<Runs />)
    expect(await screen.findByText('部分成功')).toBeInTheDocument()
    expect(screen.getByText('仓库')).toBeInTheDocument()
    expect(screen.queryByText('/src/bad.bin')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '详情' }))
    expect(screen.getByText('/src/bad.bin')).toBeInTheDocument()
    expect(screen.getByText('有文件读取失败')).toBeInTheDocument()
  })
})

describe('Browse', () => {
  it('total 为 2500 时分页，下一页请求 offset=200', async () => {
    vi.spyOn(api, 'listRepos').mockResolvedValue([
      { id: 'r1', name: '仓库1', endpointId: 'e', subPath: '', maintainer: true, createdAt: '', retentionWarning: false },
    ])
    vi.spyOn(api, 'listSnapshots').mockResolvedValue([
      { id: 's1', source: '/src', startTime: '2026-01-01T00:00:00Z', endTime: '', files: 2500, bytes: 5, partial: true },
    ])
    const ls = vi.spyOn(api, 'lsSnapshot').mockResolvedValue({
      entries: [{ name: 'a.txt', dir: false, size: 1, modTime: '2026-01-01T00:00:00Z', mode: 0o644 }],
      total: 2500,
    })
    render(<Browse />)
    await userEvent.selectOptions(await screen.findByLabelText('仓库'), 'r1')
    expect(await screen.findByText('部分')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '浏览' }))
    expect(await screen.findByText(/共 2500 项/)).toBeInTheDocument()
    expect(ls).toHaveBeenLastCalledWith('r1', 's1', '', 0, 200)
    await userEvent.click(screen.getByRole('button', { name: '下一页' }))
    await waitFor(() => expect(ls).toHaveBeenLastCalledWith('r1', 's1', '', 200, 200))
  })
})

describe('Repos', () => {
  it('全局保留策略不是永久保留时显示警告', async () => {
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
    vi.spyOn(api, 'listRepos').mockResolvedValue([
      { id: 'r1', name: '仓库1', endpointId: 'e', subPath: '', maintainer: true, createdAt: '', retentionWarning: false },
      { id: 'r2', name: '仓库2', endpointId: 'e', subPath: '', maintainer: false, createdAt: '', retentionWarning: true },
    ])
    render(<Repos />)
    expect(await screen.findByText('仓库2')).toBeInTheDocument()
    const warnings = screen.getAllByText('该仓库全局保留策略不是永久保留；wfs 任务仍按任务设置保留')
    expect(warnings).toHaveLength(1)
  })
})
