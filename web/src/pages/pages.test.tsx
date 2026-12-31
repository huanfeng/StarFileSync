import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../api'
import { renderPage } from '../test-utils'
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
  mirror: { deleteMinFiles: 50, deleteRatio: 0.1, changeRatio: 0.3, trashDays: 0 },
  watch: false,
  schedule: { kind: 'manual' as const },
  excludes: [],
  retention: null,
  enabled: true,
}

const idle = { blocked: false, blockedMessage: '', lastMessage: '', watchDegraded: false, mirrorProgress: null }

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

describe('Overview pause', () => {
  function setup(paused: boolean) {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([])
    const getPause = vi.spyOn(api, 'getPause').mockResolvedValue({ paused })
    renderPage(<Overview />)
    return getPause
  }

  it('未暂停时没有横幅，显示「暂停自动运行」', async () => {
    setup(false)
    expect(await screen.findByRole('button', { name: /暂停自动运行/ })).toBeInTheDocument()
    expect(screen.queryByText(/所有任务已暂停/)).not.toBeInTheDocument()
  })

  it('点击「暂停自动运行」调用 setPause(true)', async () => {
    const getPause = setup(false)
    const setPause = vi.spyOn(api, 'setPause').mockResolvedValue({ paused: true })
    await userEvent.click(await screen.findByRole('button', { name: /暂停自动运行/ }))
    expect(setPause).toHaveBeenCalledWith(true)
    await waitFor(() => expect(getPause.mock.calls.length).toBeGreaterThan(1))
  })

  it('暂停时显示横幅，点击「恢复」调用 setPause(false)', async () => {
    setup(true)
    expect(await screen.findByText(/所有任务已暂停（定时与文件监听不会触发）/)).toBeInTheDocument()
    const setPause = vi.spyOn(api, 'setPause').mockResolvedValue({ paused: false })
    await userEvent.click(screen.getByRole('button', { name: '恢复' }))
    expect(setPause).toHaveBeenCalledWith(false)
  })

  it('「全部运行」调用 runAll 并 toast 数量', async () => {
    setup(false)
    const runAll = vi.spyOn(api, 'runAll').mockResolvedValue({ ok: true, count: 3 })
    await userEvent.click(await screen.findByRole('button', { name: /全部运行/ }))
    expect(runAll).toHaveBeenCalled()
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith('已触发 3 个任务'))
  })
})

describe('Overview pause busy', () => {
  it('「全部运行」请求未完成前按钮禁用，不会重复调用', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([])
    vi.spyOn(api, 'getPause').mockResolvedValue({ paused: false })
    let done!: (v: { ok: boolean; count: number }) => void
    const runAll = vi.spyOn(api, 'runAll').mockReturnValue(new Promise((r) => (done = r)))
    renderPage(<Overview />)
    const btn = await screen.findByRole('button', { name: /全部运行/ })
    await userEvent.click(btn)
    expect(btn).toBeDisabled()
    expect(screen.getByRole('button', { name: /暂停自动运行/ })).toBeDisabled()
    await userEvent.click(btn)
    expect(runAll).toHaveBeenCalledTimes(1)
    await act(async () => done({ ok: true, count: 1 }))
    await waitFor(() => expect(btn).toBeEnabled())
  })

  it('runAll 失败时 toast.error', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([])
    vi.spyOn(api, 'getPause').mockResolvedValue({ paused: false })
    vi.spyOn(api, 'runAll').mockRejectedValue(new Error('boom'))
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: /全部运行/ }))
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(expect.stringContaining('boom')))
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

describe('Overview stop', () => {
  const runningStatus = {
    taskId: 't1', running: true, pending: false, nextRun: null, progress: null,
    lastStatus: '', lastFinished: null, ...idle,
  }
  it('空闲时不显示「停止」', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([{ ...runningStatus, running: false }])
    renderPage(<Overview />)
    expect(await screen.findByRole('button', { name: '立即运行' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: '停止' })).not.toBeInTheDocument()
  })
  it('运行中点「停止」先确认，确认后调用 cancelTask 并提示', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([runningStatus])
    const cancelTask = vi.spyOn(api, 'cancelTask').mockResolvedValue({ ok: true })
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '停止' }))
    const dlg = await screen.findByRole('dialog')
    expect(dlg).toHaveTextContent('确定停止「文档备份」的本次运行？')
    expect(dlg).toHaveTextContent('已传输的内容会保留，下次运行会继续')
    expect(cancelTask).not.toHaveBeenCalled()
    await userEvent.click(within(dlg).getByRole('button', { name: '停止' }))
    await waitFor(() => expect(cancelTask).toHaveBeenCalledWith('t1'))
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith('已请求停止'))
  })
  it('镜像任务的说明提到已复制的文件留在目标中', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([{ ...task, mode: 'mirror' as const }])
    vi.spyOn(api, 'status').mockResolvedValue([runningStatus])
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '停止' }))
    expect(await screen.findByRole('dialog')).toHaveTextContent('已复制到目标的文件会保留')
  })
  it('取消对话框不调用 cancelTask', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([runningStatus])
    const cancelTask = vi.spyOn(api, 'cancelTask').mockResolvedValue({ ok: true })
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '停止' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '取消' }))
    expect(cancelTask).not.toHaveBeenCalled()
  })
  it('请求发出后「停止」保持禁用，直到运行结束；下次运行时恢复可用', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    const status = vi.spyOn(api, 'status').mockResolvedValue([runningStatus])
    let done!: (v: { ok: boolean }) => void
    const cancelTask = vi.spyOn(api, 'cancelTask').mockReturnValue(new Promise((r) => (done = r)))
    renderPage(<Overview />)
    const btn = await screen.findByRole('button', { name: '停止' })
    await userEvent.click(btn)
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '停止' }))
    await waitFor(() => expect(btn).toBeDisabled())
    expect(cancelTask).toHaveBeenCalledTimes(1)
    await act(async () => done({ ok: true }))
    // 请求已返回但运行尚未退出：仍禁用，避免再点得到 409
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith('已请求停止'))
    // 等确认框的关闭动画结束，页面上的按钮才重新可被查到
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: '停止' })).toBeDisabled()
    // 运行结束后按钮消失；再次运行时恢复可用
    status.mockResolvedValue([{ ...runningStatus, running: false }])
    await waitFor(() => expect(screen.queryByRole('button', { name: '停止' })).not.toBeInTheDocument(), { timeout: 3000 })
    status.mockResolvedValue([runningStatus])
    await waitFor(() => expect(screen.getByRole('button', { name: '停止' })).toBeEnabled(), { timeout: 3000 })
  })
  it('cancelTask 失败后「停止」恢复可用', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([runningStatus])
    vi.spyOn(api, 'cancelTask').mockRejectedValue(new Error('boom'))
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '停止' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '停止' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(expect.stringContaining('boom')))
    await waitFor(() => expect(screen.getByRole('button', { name: '停止' })).toBeEnabled())
  })
  it('cancelTask 返回 409 时用 toast 显示后端原因', async () => {
    vi.spyOn(api, 'listTasks').mockResolvedValue([task])
    vi.spyOn(api, 'status').mockResolvedValue([runningStatus])
    vi.spyOn(api, 'cancelTask').mockRejectedValue(new ApiError(409, '任务当前没有运行'))
    renderPage(<Overview />)
    await userEvent.click(await screen.findByRole('button', { name: '停止' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '停止' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(expect.stringContaining('任务当前没有运行')))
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

describe('Repos', () => {
  it('全局保留策略不是永久保留时显示警告', async () => {
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
    vi.spyOn(api, 'listRepos').mockResolvedValue([
      repo1,
      { ...repo1, id: 'r2', name: '仓库2', maintainer: false, retentionWarning: true },
    ])
    renderPage(<Repos />)
    expect(await screen.findByText('仓库2')).toBeInTheDocument()
    const warnings = screen.getAllByText('该备份库的全局保留策略不是永久保留；starfilesync 任务仍按任务设置保留')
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

describe('Repos 完整性校验', () => {
  it('显示最近结果，点「立即校验」调用接口；进行中时按钮禁用', async () => {
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
    vi.spyOn(api, 'listRepos').mockResolvedValue([
      { ...repo1, lastVerify: { at: '2026-01-02T03:04:05Z', ok: false, message: '缺少数据块' } },
      { ...repo1, id: 'r2', name: '仓库2', busy: true },
    ])
    const verify = vi.spyOn(api, 'verifyRepo').mockResolvedValue({ ok: true })
    renderPage(<Repos />)
    expect(await screen.findByText('未通过')).toBeInTheDocument()
    expect(screen.getByText('维护或校验中…')).toBeInTheDocument()
    const [first, second] = screen.getAllByRole('button', { name: '立即校验' })
    expect(second).toBeDisabled()
    await userEvent.click(first)
    expect(verify).toHaveBeenCalledWith('r1')
  })
})
