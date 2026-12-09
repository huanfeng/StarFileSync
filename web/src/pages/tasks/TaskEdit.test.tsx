import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type Endpoint, type Repo, type Task } from '../../api'
import { ConfirmProvider } from '../../components/ui/confirm'
import { TooltipProvider } from '../../components/ui/tooltip'
import { selectOption } from '../../test-utils'
import { TaskEdit } from './TaskEdit'
import { TaskList } from './TaskList'

const endpoints: Endpoint[] = [
  { id: 'e1', name: '本地盘', kind: 'local', path: '/data', params: {}, secrets: {} },
  { id: 'e2', name: 'NAS', kind: 'webdav', path: '/', params: {}, secrets: {} },
]
const repos: Repo[] = [
  { id: 'r1', name: '仓库1', endpointId: 'e1', subPath: 'wfs-backup', maintainer: true, createdAt: '', retentionWarning: false },
  { id: 'r2', name: '仓库2', endpointId: 'e2', subPath: 'kopia', maintainer: true, createdAt: '', retentionWarning: false },
]
const mirrorTask: Task = {
  id: 't1', name: '照片镜像', mode: 'mirror', sourceEndpointId: '', sourcePath: '/photos',
  targetRepoIds: [], mirrorTargets: [{ endpointId: 'e2', subPath: 'photos' }],
  mirror: { deleteMinFiles: 50, deleteRatio: 0.25, trashDays: 0 }, watch: true,
  schedule: { kind: 'manual' }, excludes: ['*.tmp'], retention: null, enabled: true,
}
const backupTask: Task = {
  ...mirrorTask, id: 't2', name: '文档备份', mode: 'backup', sourcePath: '/docs', targetRepoIds: ['r1'],
  mirrorTargets: [], watch: false, schedule: { kind: 'daily', at: '03:00' },
}

beforeEach(() => {
  vi.spyOn(api, 'listEndpoints').mockResolvedValue(endpoints)
  vi.spyOn(api, 'listRepos').mockResolvedValue(repos)
  vi.spyOn(api, 'listTasks').mockResolvedValue([mirrorTask, backupTask])
  vi.spyOn(api, 'browseEndpoint').mockResolvedValue({ path: '', entries: [] })
})
afterEach(() => vi.restoreAllMocks())

function Where() {
  const l = useLocation()
  return <div data-testid="where">{l.pathname + l.search}</div>
}

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <TooltipProvider>
        <ConfirmProvider>
          <MemoryRouter initialEntries={[path]}>
            <Routes>
              <Route path="/tasks" element={<TaskList />} />
              <Route path="/tasks/:id" element={<TaskEdit />} />
              <Route path="*" element={<div />} />
            </Routes>
            <Where />
          </MemoryRouter>
        </ConfirmProvider>
      </TooltipProvider>
    </QueryClientProvider>,
  )
}

describe('TaskEdit 镜像', () => {
  it('回显删除比例为百分比，模式只读，修改后提交只带镜像字段', async () => {
    const update = vi.spyOn(api, 'updateTask').mockResolvedValue(mirrorTask)
    renderAt('/tasks/t1')
    const pct = await screen.findByLabelText('且超过 X%')
    expect(pct).toHaveValue(25)
    expect(screen.getByLabelText('至少 N 个文件')).toHaveAttribute('min', '1')
    expect(screen.queryByRole('radio', { name: /^备份/ })).not.toBeInTheDocument()
    await userEvent.clear(pct)
    await userEvent.type(pct, '30')
    const trash = screen.getByLabelText('回收站保留天数')
    await userEvent.clear(trash)
    await userEvent.type(trash, '7')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const [id, got] = update.mock.calls[0]
    expect(id).toBe('t1')
    expect(got.mode).toBe('mirror')
    expect(got.mirror?.deleteRatio).toBeCloseTo(0.3)
    expect(got.mirror?.trashDays).toBe(7)
    expect(got.mirrorTargets).toEqual([{ endpointId: 'e2', subPath: 'photos' }])
    expect(got.watch).toBe(true)
    expect(got.excludes).toEqual(['*.tmp'])
    expect('targetRepoIds' in got).toBe(false)
    expect(await screen.findByTestId('where')).toHaveTextContent('/tasks')
  })

  it('改为存储位置源后不再显示监听开关，提交 watch=false', async () => {
    const update = vi.spyOn(api, 'updateTask').mockResolvedValue(mirrorTask)
    renderAt('/tasks/t1')
    expect(await screen.findByLabelText('文件变化时自动运行')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('radio', { name: '存储位置' }))
    expect(screen.queryByLabelText('文件变化时自动运行')).not.toBeInTheDocument()
    await selectOption('源存储位置', '本地盘')
    const src = screen.getByLabelText('源路径')
    await userEvent.clear(src)
    await userEvent.type(src, 'pics')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const got = update.mock.calls[0][1]
    expect(got.sourceEndpointId).toBe('e1')
    expect(got.sourcePath).toBe('pics')
    expect(got.watch).toBe(false)
  })
})

describe('TaskEdit 来源切换与高级选项约束', () => {
  it('来源从本机切到存储位置（及反向）时清空源路径', async () => {
    renderAt('/tasks/t1')
    expect(await screen.findByLabelText('源路径')).toHaveValue('/photos')
    await userEvent.click(screen.getByRole('radio', { name: '存储位置' }))
    expect(screen.getByLabelText('源路径')).toHaveValue('')
    await userEvent.type(screen.getByLabelText('源路径'), 'pics')
    await userEvent.click(screen.getByRole('radio', { name: '本机' }))
    expect(screen.getByLabelText('源路径')).toHaveValue('')
  })

  it.each([
    ['至少 N 个文件', '0', '至少为 1'],
    ['且超过 X%', '0', '须大于 0'],
    ['回收站保留天数', '4000', '须在 0 到 3650 之间'],
  ])('%s 不合法时显示原因并禁用保存', async (label, value, msg) => {
    renderAt('/tasks/t1')
    const input = await screen.findByLabelText(label)
    await userEvent.clear(input)
    await userEvent.type(input, value)
    expect(screen.getByText(msg)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled()
  })
})

describe('TaskEdit 备份', () => {
  it('可勾选多个备份库，提交只带备份字段', async () => {
    const update = vi.spyOn(api, 'updateTask').mockResolvedValue(backupTask)
    renderAt('/tasks/t2')
    await userEvent.click(await screen.findByRole('checkbox', { name: /仓库2/ }))
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    const got = update.mock.calls[0][1]
    expect(got.mode).toBe('backup')
    expect(got.targetRepoIds).toEqual(['r1', 'r2'])
    expect(got.schedule).toEqual({ kind: 'daily', at: '03:00' })
    expect('mirrorTargets' in got).toBe(false)
    expect('mirror' in got).toBe(false)
  })

  it('调度改为每周时用默认值', async () => {
    const update = vi.spyOn(api, 'updateTask').mockResolvedValue(backupTask)
    renderAt('/tasks/t2')
    await screen.findByLabelText('调度方式')
    await selectOption('调度方式', '每周')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1))
    expect(update.mock.calls[0][1].schedule).toEqual({ kind: 'weekly', weekday: 0, at: '04:00' })
  })

  it('任务不存在时提示', async () => {
    renderAt('/tasks/nope')
    expect(await screen.findByText('任务不存在或已被删除')).toBeInTheDocument()
  })
})

describe('TaskList', () => {
  it('列出目标名称；备份任务有浏览版本入口', async () => {
    renderAt('/tasks')
    const row = (await screen.findByText('文档备份')).closest('tr')!
    expect(await within(row).findByText('仓库1')).toBeInTheDocument()
    expect(within(row).getByText('每天 03:00')).toBeInTheDocument()
    const mrow = screen.getByText('照片镜像').closest('tr')!
    expect(await within(mrow).findByText(/NAS/)).toBeInTheDocument()
    expect(within(mrow).queryByRole('button', { name: '浏览版本' })).not.toBeInTheDocument()
    await userEvent.click(within(row).getByRole('button', { name: '浏览版本' }))
    expect(screen.getByTestId('where')).toHaveTextContent('/repos/r1?task=t2')
  })

  it('删除先确认，确认后调用 deleteTask', async () => {
    const del = vi.spyOn(api, 'deleteTask').mockResolvedValue()
    renderAt('/tasks')
    const row = (await screen.findByText('文档备份')).closest('tr')!
    await userEvent.click(within(row).getByRole('button', { name: '删除' }))
    expect(await screen.findByText('删除任务「文档备份」？')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '删除' }))
    await waitFor(() => expect(del).toHaveBeenCalledWith('t2'))
  })

  it('运行调用 runTask', async () => {
    const run = vi.spyOn(api, 'runTask').mockResolvedValue({ ok: true })
    renderAt('/tasks')
    const row = (await screen.findByText('照片镜像')).closest('tr')!
    await userEvent.click(within(row).getByRole('button', { name: '运行' }))
    await waitFor(() => expect(run).toHaveBeenCalledWith('t1'))
  })
})
