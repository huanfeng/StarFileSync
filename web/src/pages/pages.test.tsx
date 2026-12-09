import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../api'
import { renderPage } from '../test-utils'
import { Browse } from './Browse'
import { Overview } from './Overview'
import { Repos } from './Repos'
import { Runs } from './Runs'

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn(), loading: vi.fn() } }))
import { toast } from 'sonner'

afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
  vi.mocked(toast.error).mockClear()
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
  it('没有任务时显示空状态，「新建任务」指向 /tasks/new', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([])
    vi.spyOn(api, 'status').mockResolvedValue([])
    renderPage(<Overview />)
    const links = await screen.findAllByRole('link', { name: /新建任务/ })
    expect(links.length).toBeGreaterThan(0)
    for (const l of links) expect(l).toHaveAttribute('href', '/tasks/new')
    expect(screen.getByText(/镜像/)).toBeInTheDocument()
  })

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
    renderPage(<Overview />)
    expect(await screen.findByText(/已处理 12 个文件/)).toBeInTheDocument()
    expect(screen.getByText(/\/src\/a\.txt/)).toBeInTheDocument()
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
  it('blocked 显示待确认和原因；确认对话框复述原因，确认后调用 confirmTask', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([blockedStatus])
    const confirmTask = vi.spyOn(api, 'confirmTask').mockResolvedValue({ ok: true })
    renderPage(<Overview />)
    expect(await screen.findByText('待确认')).toBeInTheDocument()
    expect(screen.getByText('将删除 80 个文件')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '确认执行一次' }))
    const dlg = await screen.findByRole('dialog')
    expect(dlg).toHaveTextContent('将删除 80 个文件')
    expect(confirmTask).not.toHaveBeenCalled()
    await userEvent.click(within(dlg).getByRole('button', { name: '确认执行' }))
    await waitFor(() => expect(confirmTask).toHaveBeenCalledWith('t1'))
  })
  it('取消确认对话框不调用 confirmTask', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([blockedStatus])
    const confirmTask = vi.spyOn(api, 'confirmTask').mockResolvedValue({ ok: true })
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '确认执行一次' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '取消' }))
    expect(confirmTask).not.toHaveBeenCalled()
  })
  it('confirmTask 返回 409 时用 toast 显示后端原因', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([blockedStatus])
    vi.spyOn(api, 'confirmTask').mockRejectedValue(new ApiError(409, '当前没有需要确认的事项'))
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '确认执行一次' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '确认执行' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(expect.stringContaining('当前没有需要确认的事项')))
  })
  it('监听降级时显示提示', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([{ ...blockedStatus, blocked: false, lastStatus: '', watchDegraded: true }])
    renderPage(<Overview />)
    expect(await screen.findByText(/文件监听已降级/)).toBeInTheDocument()
  })
})

const run = {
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
}
const repo1 = { id: 'r1', name: '仓库1', endpointId: 'e1', subPath: '', maintainer: true, createdAt: '', retentionWarning: false }

describe('Runs', () => {
  it('partial 行可展开查看 FailedPaths，目标列显示备份库名', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'listRepos').mockResolvedValue([repo1])
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
    vi.spyOn(api, 'listRuns').mockResolvedValue([run])
    renderPage(<Runs />)
    expect(await screen.findByText('部分成功')).toBeInTheDocument()
    expect(await screen.findByText('仓库1')).toBeInTheDocument()
    expect(screen.queryByText('/src/bad.bin')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '详情' }))
    expect(screen.getByText('/src/bad.bin')).toBeInTheDocument()
    expect(screen.getByText('有文件读取失败')).toBeInTheDocument()
  })
  it('镜像记录的目标列显示存储位置名而不是「端点」', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'listRepos').mockResolvedValue([])
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([
      { id: 'e9', name: 'NAS', kind: 'smb', path: 'x', params: {}, secrets: {} },
    ])
    vi.spyOn(api, 'listRuns').mockResolvedValue([
      { ...run, status: 'success', targetKind: 'endpoint' as const, repoId: 'e9' },
      { ...run, id: 2, status: 'success', targetKind: 'endpoint' as const, repoId: 'abcdef0123456789' },
    ])
    renderPage(<Runs />)
    expect(await screen.findByText('NAS')).toBeInTheDocument()
    expect(screen.queryByText('端点')).not.toBeInTheDocument()
    // 找不到名称时回退显示 id 前 8 位
    expect(screen.getByText('abcdef01')).toBeInTheDocument()
  })
})

describe('Browse', () => {
  it('?task= 自动选中备份库并按任务过滤；total 为 2500 时分页，下一页请求 offset=200', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'listRepos').mockResolvedValue([repo1])
    const snaps = vi.spyOn(api, 'listSnapshots').mockResolvedValue([
      { id: 's1', source: '/src', startTime: '2026-01-01T00:00:00Z', endTime: '', files: 2500, bytes: 5, partial: true },
    ])
    const ls = vi.spyOn(api, 'lsSnapshot').mockResolvedValue({
      entries: [{ name: 'a.txt', dir: false, size: 1, modTime: '2026-01-01T00:00:00Z', mode: 0o644 }],
      total: 2500,
    })
    renderPage(<Browse />, '/browse?task=t1')
    expect(await screen.findByText('部分')).toBeInTheDocument()
    expect(snaps).toHaveBeenCalledWith('r1', 't1')
    await userEvent.click(screen.getByRole('button', { name: '浏览' }))
    expect(await screen.findByText(/共 2500 项/)).toBeInTheDocument()
    expect(ls).toHaveBeenLastCalledWith('r1', 's1', '', 0, 200)
    await userEvent.click(screen.getByRole('button', { name: '下一页' }))
    await waitFor(() => expect(ls).toHaveBeenLastCalledWith('r1', 's1', '', 200, 200))
  })

  it('恢复对话框的目标目录带「浏览…」，提交时传入填写的目录', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'listRepos').mockResolvedValue([repo1])
    vi.spyOn(api, 'listSnapshots').mockResolvedValue([
      { id: 's1', source: '/src', startTime: '2026-01-01T00:00:00Z', endTime: '', files: 1, bytes: 5, partial: false },
    ])
    vi.spyOn(api, 'lsSnapshot').mockResolvedValue({
      entries: [{ name: 'a.txt', dir: false, size: 1, modTime: '2026-01-01T00:00:00Z', mode: 0o644 }],
      total: 1,
    })
    const restore = vi.spyOn(api, 'restore').mockResolvedValue({ ok: true, files: 1, dirs: 0, bytes: 1 })
    renderPage(<Browse />, '/browse?task=t1')
    await userEvent.click(await screen.findByRole('button', { name: '浏览' }))
    await userEvent.click(await screen.findByRole('button', { name: '恢复到…' }))
    const dlg = await screen.findByRole('dialog')
    expect(within(dlg).getByRole('button', { name: /浏览…/ })).toBeInTheDocument()
    await userEvent.type(within(dlg).getByLabelText('目标目录'), '/tmp/out')
    await userEvent.click(within(dlg).getByRole('button', { name: '开始恢复' }))
    await waitFor(() => expect(restore).toHaveBeenCalledWith('r1', 's1', { path: 'a.txt', destDir: '/tmp/out', overwrite: false }))
    expect(await within(dlg).findByText(/恢复完成/)).toBeInTheDocument()
  })
})

describe('Repos', () => {
  it('全局保留策略不是永久保留时显示警告', async () => {
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
    vi.spyOn(api, 'listRepos').mockResolvedValue([
      repo1,
      { ...repo1, id: 'r2', name: '仓库2', maintainer: false, retentionWarning: true },
    ])
    renderPage(<Repos />)
    expect(await screen.findByText('仓库2')).toBeInTheDocument()
    const warnings = screen.getAllByText('该备份库的全局保留策略不是永久保留；wfs 任务仍按任务设置保留')
    expect(warnings).toHaveLength(1)
  })

  it('断开备份库先弹确认对话框', async () => {
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
    vi.spyOn(api, 'listRepos').mockResolvedValue([repo1])
    const del = vi.spyOn(api, 'deleteRepo').mockResolvedValue(undefined)
    renderPage(<Repos />)
    await userEvent.click(await screen.findByRole('button', { name: '断开' }))
    const dlg = await screen.findByRole('dialog')
    expect(dlg).toHaveTextContent('数据不会被删除')
    expect(del).not.toHaveBeenCalled()
    await userEvent.click(within(dlg).getByRole('button', { name: '断开' }))
    await waitFor(() => expect(del).toHaveBeenCalledWith('r1'))
  })
})
