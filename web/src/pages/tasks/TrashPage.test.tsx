import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type FileEntry, type Task } from '../../api'
import { TrashPage } from './TrashPage'

const task: Task = {
  id: 't1', name: '照片', mode: 'mirror', sourceEndpointId: '', sourcePath: '/src', targetRepoIds: [],
  mirrorTargets: [{ endpointId: 'e1', subPath: 'photo' }],
  mirror: { deleteMinFiles: 50, deleteRatio: 0.1, changeRatio: 0.3, trashDays: 30 },
  watch: false, schedule: { kind: 'manual' }, excludes: [], retention: null, enabled: true,
}
const entry = (name: string, isDir: boolean): FileEntry => ({ path: name, name, isDir, size: 3, modTime: null })

let files: Record<string, FileEntry[]>
beforeEach(() => {
  files = {
    'photo/.starfilesync-trash': [entry('2026-12-29', true), entry('2026-12-30', true), entry('other', true)],
    'photo/.starfilesync-trash/2026-12-30': [entry('a.jpg', false), entry('旅行', true)],
    'photo/.starfilesync-trash/2026-12-30/旅行': [entry('b.jpg', false)],
  }
  vi.spyOn(api, 'listTasks').mockResolvedValue([task])
  vi.spyOn(api, 'listEndpoints').mockResolvedValue([])
  vi.spyOn(api, 'listEndpointFiles').mockImplementation(async (_id, path) => ({
    path, entries: files[path] ?? [], truncated: false, notFound: !files[path],
  }))
})
afterEach(() => vi.restoreAllMocks())

function renderPage(id = 't1') {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[`/tasks/${id}/trash`]}>
        <Routes>
          <Route path="/tasks/:id/trash" element={<TrashPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('TrashPage', () => {
  it('默认打开最近一天，进入目录后还原单个文件到源目录', async () => {
    const restore = vi.spyOn(api, 'restoreTrash').mockResolvedValue({ files: 1, bytes: 3, skipped: 0, failed: 0, firstError: '' })
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: '旅行/' }))
    expect(screen.queryByRole('button', { name: 'other' })).not.toBeInTheDocument()
    await userEvent.click(await screen.findByRole('button', { name: '还原 b.jpg' }))
    const dlg = await screen.findByRole('dialog')
    await userEvent.click(within(dlg).getByRole('button', { name: '开始还原' }))
    await waitFor(() =>
      expect(restore).toHaveBeenCalledWith('t1', {
        endpointId: 'e1', subPath: 'photo', day: '2026-12-30', path: '旅行/b.jpg', destDir: '', overwrite: false,
      }),
    )
    expect(await within(dlg).findByRole('status')).toHaveTextContent('已还原 1 个文件')
  })

  it('还原到其他目录必须填写路径；显示跳过与失败', async () => {
    const restore = vi.spyOn(api, 'restoreTrash').mockResolvedValue({ files: 1, bytes: 3, skipped: 2, failed: 1, firstError: 'x: 拒绝访问' })
    renderPage()
    await userEvent.click(await screen.findByRole('button', { name: '还原当天全部' }))
    const dlg = await screen.findByRole('dialog')
    await userEvent.click(within(dlg).getByRole('radio', { name: '其他目录' }))
    expect(within(dlg).getByRole('button', { name: '开始还原' })).toBeDisabled()
    await userEvent.type(within(dlg).getByLabelText('目标目录'), '/tmp/out')
    await userEvent.click(within(dlg).getByRole('switch', { name: '覆盖已存在的文件' }))
    await userEvent.click(within(dlg).getByRole('button', { name: '开始还原' }))
    await waitFor(() => expect(restore.mock.calls[0]![1]).toMatchObject({ path: '', destDir: '/tmp/out', overwrite: true }))
    const st = await within(dlg).findByRole('status')
    expect(st).toHaveTextContent('2 个已存在')
    expect(st).toHaveTextContent('1 个失败，例如 x: 拒绝访问')
  })

  it('回收站为空、读取失败、任务不存在', async () => {
    files = {}
    renderPage()
    expect(await screen.findByText('回收站是空的')).toBeInTheDocument()
  })

  it('连接失败时显示原因，不说成空的', async () => {
    vi.spyOn(api, 'listEndpointFiles').mockResolvedValue({ path: '', entries: [], truncated: false, error: '连接超时' })
    renderPage()
    expect(await screen.findByRole('alert')).toHaveTextContent('连接超时')
    expect(screen.queryByText('回收站是空的')).not.toBeInTheDocument()
  })

  it('任务不存在', async () => {
    renderPage('nope')
    expect(await screen.findByText('任务不存在，或不是镜像任务')).toBeInTheDocument()
  })
})
