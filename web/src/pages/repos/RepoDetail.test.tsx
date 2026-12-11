import { render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type Snapshot, type Task } from '../../api'
import { ConfirmProvider } from '../../components/ui/confirm'
import { TooltipProvider } from '../../components/ui/tooltip'
import '../../test-utils'
import { BrowseRedirect } from './BrowseRedirect'
import { RepoDetail } from './RepoDetail'

afterEach(() => vi.restoreAllMocks())

const repo1 = { id: 'r1', name: '仓库1', endpointId: 'e1', subPath: '', maintainer: true, createdAt: '', retentionWarning: false }
const task: Task = {
  id: 't1', name: '文档备份', mode: 'backup', sourceEndpointId: '', sourcePath: '/src',
  targetRepoIds: ['r1'], mirrorTargets: [], mirror: { deleteMinFiles: 50, deleteRatio: 0.1, trashDays: 0 },
  watch: false, schedule: { kind: 'manual' }, excludes: [], retention: null, enabled: true,
}
const snap = (id: string, source: string, startTime: string, extra: Partial<Snapshot> = {}): Snapshot => ({
  id, source, startTime, endTime: '', files: 1, bytes: 5, partial: false, ...extra,
})
const entry = { name: 'a.txt', dir: false, size: 1, modTime: '2026-01-01T00:00:00Z', mode: 0o644 }

function Where() {
  const l = useLocation()
  return <div data-testid="where">{l.pathname + l.search}</div>
}

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <TooltipProvider>
          <ConfirmProvider>
            <Routes>
              <Route path="/repos" element={<div>列表页</div>} />
              <Route path="/repos/:id" element={<RepoDetail />} />
              <Route path="/browse" element={<BrowseRedirect />} />
            </Routes>
            <Where />
          </ConfirmProvider>
        </TooltipProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

function mockBase(snaps: Snapshot[]) {
  vi.spyOn(api, 'listTasks').mockResolvedValue([task])
  vi.spyOn(api, 'listRepos').mockResolvedValue([repo1])
  return vi.spyOn(api, 'listSnapshots').mockResolvedValue(snaps)
}

describe('RepoDetail', () => {
  it('按来源分组（任务名优先，否则源路径），默认选中最新版本并列出目录', async () => {
    mockBase([
      snap('s1', '/src', '2026-01-01T00:00:00Z'),
      snap('s2', '/src', '2026-01-03T00:00:00Z'),
      snap('s3', '/other', '2026-01-02T00:00:00Z'),
    ])
    const ls = vi.spyOn(api, 'lsSnapshot').mockResolvedValue({ entries: [entry], total: 1 })
    renderAt('/repos/r1')
    expect(await screen.findByText('文档备份')).toBeInTheDocument()
    expect(screen.getByText('/other')).toBeInTheDocument()
    expect(await screen.findByText('a.txt')).toBeInTheDocument()
    expect(ls).toHaveBeenLastCalledWith('r1', 's2', '', 0, 200)
    // 点另一个版本后右栏改列该版本
    const group = screen.getByText('/other').closest('section')!
    await userEvent.click(within(group).getByRole('button', { name: /文件/ }))
    await waitFor(() => expect(ls).toHaveBeenLastCalledWith('r1', 's3', '', 0, 200))
  })

  it('?task=t1 时按任务过滤；total 为 2500 时分页，下一页请求 offset=200', async () => {
    const snaps = mockBase([snap('s1', '/src', '2026-01-01T00:00:00Z', { partial: true })])
    const ls = vi.spyOn(api, 'lsSnapshot').mockResolvedValue({ entries: [entry], total: 2500 })
    renderAt('/repos/r1?task=t1')
    expect(await screen.findByText('部分')).toBeInTheDocument()
    expect(snaps).toHaveBeenCalledWith('r1', 't1')
    expect(await screen.findByText(/共 2500 项/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '下一页' }))
    await waitFor(() => expect(ls).toHaveBeenLastCalledWith('r1', 's1', '', 200, 200))
  })

  it('恢复对话框沿用 PathField，提交时传入填写的目录', async () => {
    mockBase([snap('s1', '/src', '2026-01-01T00:00:00Z')])
    vi.spyOn(api, 'lsSnapshot').mockResolvedValue({ entries: [entry], total: 1 })
    const restore = vi.spyOn(api, 'restore').mockResolvedValue({ ok: true, files: 1, dirs: 0, bytes: 1 })
    renderAt('/repos/r1')
    await userEvent.click(await screen.findByRole('button', { name: '恢复到…' }))
    const dlg = await screen.findByRole('dialog')
    expect(within(dlg).getByRole('button', { name: /浏览…/ })).toBeInTheDocument()
    await userEvent.type(within(dlg).getByLabelText('目标目录'), '/tmp/out')
    await userEvent.click(within(dlg).getByRole('button', { name: '开始恢复' }))
    await waitFor(() =>
      expect(restore).toHaveBeenCalledWith('r1', 's1', { path: 'a.txt', destDir: '/tmp/out', overwrite: false }),
    )
    expect(await within(dlg).findByText(/恢复完成/)).toBeInTheDocument()
  })

  it('?task 指向不存在的任务时提示并可显示全部', async () => {
    const snaps = mockBase([snap('s1', '/src', '2026-01-01T00:00:00Z')])
    vi.spyOn(api, 'lsSnapshot').mockResolvedValue({ entries: [entry], total: 1 })
    renderAt('/repos/r1?task=gone')
    expect(await screen.findByText('任务不存在或已删除')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '显示全部' }))
    expect(await screen.findByText('a.txt')).toBeInTheDocument()
    expect(snaps).toHaveBeenCalledWith('r1', undefined)
    expect(screen.queryByText('任务不存在或已删除')).not.toBeInTheDocument()
  })

  it('备份库不存在时提示', async () => {
    mockBase([])
    renderAt('/repos/nope')
    expect(await screen.findByText('备份库不存在或已被删除')).toBeInTheDocument()
  })
})

describe('BrowseRedirect', () => {
  it('/browse?task=t1 重定向到 /repos/r1?task=t1', async () => {
    mockBase([])
    vi.spyOn(api, 'lsSnapshot').mockResolvedValue({ entries: [], total: 0 })
    renderAt('/browse?task=t1')
    await waitFor(() => expect(screen.getByTestId('where')).toHaveTextContent('/repos/r1?task=t1'))
  })

  it('任务不存在或没有备份库 → /repos', async () => {
    mockBase([])
    renderAt('/browse?task=nope')
    expect(await screen.findByText('列表页')).toBeInTheDocument()
    expect(screen.getByTestId('where')).toHaveTextContent(/^\/repos$/)
  })

  it('/browse 无参 → /repos', async () => {
    mockBase([])
    renderAt('/browse')
    expect(await screen.findByText('列表页')).toBeInTheDocument()
    expect(screen.getByTestId('where')).toHaveTextContent(/^\/repos$/)
  })
})
