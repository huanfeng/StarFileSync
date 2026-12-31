import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type Endpoint, type Task } from '../../api'
import { selectOption } from '../../test-utils'
import { TaskWizard } from './TaskWizard'

const nas: Endpoint = { id: 'e1', name: 'NAS', kind: 'smb', path: 'Public', params: { host: 'nas' }, secrets: {} }

let endpoints: Endpoint[]

beforeEach(() => {
  endpoints = [nas]
  vi.spyOn(api, 'listEndpoints').mockImplementation(async () => [...endpoints])
  vi.spyOn(api, 'listRepos').mockResolvedValue([])
  vi.spyOn(api, 'browseEndpoint').mockResolvedValue({ path: '', entries: [] })
  vi.spyOn(api, 'browseLocal').mockResolvedValue({ path: '/', entries: [] })
})
afterEach(() => vi.restoreAllMocks())

function createdTask(): Task {
  return {
    id: 't1', name: 'x', mode: 'backup', sourceEndpointId: '', sourcePath: '/src', targetRepoIds: [],
    mirrorTargets: [], mirror: { deleteMinFiles: 50, deleteRatio: 0.1, changeRatio: 0.3, trashDays: 0 }, watch: false,
    schedule: { kind: 'manual' }, excludes: [], retention: null, enabled: true,
  }
}

function renderWizard() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={['/tasks/new']}>
        <Routes>
          <Route path="/tasks/new" element={<TaskWizard />} />
          <Route path="/" element={<div>概览页</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

const next = () => userEvent.click(screen.getByRole('button', { name: '下一步' }))

/** 选模式 → 填本机源 → 到第 3 步 */
async function toTargetStep(mode: '备份' | '镜像', src = '/src') {
  await userEvent.click(screen.getByRole('radio', { name: new RegExp(`^${mode}`) }))
  await next()
  await userEvent.type(screen.getByLabelText('源路径'), src)
  await next()
}

async function pickStorage(label = '存储位置', name = 'NAS') {
  await screen.findByLabelText(label)
  await selectOption(label, name)
}

describe('TaskWizard 镜像', () => {
  it('五步走完，createTask 收到镜像目标', async () => {
    const create = vi.spyOn(api, 'createTask').mockResolvedValue(createdTask())
    renderWizard()
    await toTargetStep('镜像')
    await pickStorage()
    await userEvent.type(screen.getByLabelText('子路径'), '镜像/文档')
    await next()
    await next()
    const summary = screen.getByRole('region', { name: '任务汇总' })
    expect(summary).toHaveTextContent('镜像')
    expect(summary).toHaveTextContent('镜像/文档')
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    const got = create.mock.calls[0][0]
    expect(got.mode).toBe('mirror')
    expect(got.mirrorTargets).toEqual([{ endpointId: 'e1', subPath: '镜像/文档' }])
    expect('targetRepoIds' in got).toBe(false)
    expect(await screen.findByText('概览页')).toBeInTheDocument()
  })

  it('在第 3 步回到第 1 步切换模式再前进，源路径仍在', async () => {
    renderWizard()
    await toTargetStep('镜像', '/data/照片')
    await userEvent.click(screen.getByRole('button', { name: '上一步' }))
    await userEvent.click(screen.getByRole('button', { name: '上一步' }))
    await userEvent.click(screen.getByRole('radio', { name: /^备份/ }))
    await next()
    expect(screen.getByLabelText('源路径')).toHaveValue('/data/照片')
  })
})

describe('TaskWizard 备份', () => {
  it('检测失败：两个选项都未选中，选择并填密码之前不能下一步', async () => {
    vi.spyOn(api, 'locateRepo').mockResolvedValue({ registered: null, exists: false, error: 'timeout' })
    renderWizard()
    await toTargetStep('备份')
    await pickStorage()
    expect(await screen.findByText(/无法确定该位置是否已有备份库/)).toBeInTheDocument()
    const create = screen.getByRole('radio', { name: '创建新库' })
    const connect = screen.getByRole('radio', { name: '连接已有库' })
    expect(create).not.toBeChecked()
    expect(connect).not.toBeChecked()
    expect(screen.getByRole('button', { name: '下一步' })).toBeDisabled()
    await userEvent.click(connect)
    expect(screen.getByRole('button', { name: '下一步' })).toBeDisabled()
    await userEvent.type(screen.getByLabelText('备份库密码'), 'pw')
    expect(screen.getByRole('button', { name: '下一步' })).toBeEnabled()
  })

  it('已登记：不显示密码框，提交不建库，直接带 targetRepoIds', async () => {
    vi.spyOn(api, 'locateRepo').mockResolvedValue({ registered: 'r1', exists: true })
    const createRepo = vi.spyOn(api, 'createRepo')
    const create = vi.spyOn(api, 'createTask').mockResolvedValue(createdTask())
    renderWizard()
    await toTargetStep('备份')
    await pickStorage()
    expect(await screen.findByText(/将直接复用/)).toBeInTheDocument()
    expect(screen.queryByLabelText('备份库密码')).not.toBeInTheDocument()
    await next()
    await next()
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(createRepo).not.toHaveBeenCalled()
    const got = create.mock.calls[0][0]
    expect(got.targetRepoIds).toEqual(['r1'])
    expect('mirrorTargets' in got).toBe(false)
  })

  it('新建库：先建库再建任务，库名为任务名加「 备份库」', async () => {
    vi.spyOn(api, 'locateRepo').mockResolvedValue({ registered: null, exists: false })
    const createRepo = vi.spyOn(api, 'createRepo').mockResolvedValue({
      id: 'r9', name: '', endpointId: 'e1', subPath: 'starfilesync-backup', maintainer: true, createdAt: '', retentionWarning: false,
    })
    const create = vi.spyOn(api, 'createTask').mockResolvedValue(createdTask())
    renderWizard()
    await toTargetStep('备份', '/home/文档')
    await pickStorage()
    await userEvent.type(await screen.findByLabelText('备份库密码'), 'pw')
    await userEvent.type(screen.getByLabelText('确认密码'), 'pw')
    await next()
    await next()
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(createRepo).toHaveBeenCalledWith({
      name: '备份 文档 → NAS 备份库',
      endpointId: 'e1',
      subPath: 'starfilesync-backup',
      password: 'pw',
      mode: 'create',
    })
    expect(create.mock.calls[0][0].targetRepoIds).toEqual(['r9'])
  })

  it('创建时位置上已有库：切到连接模式并提示', async () => {
    vi.spyOn(api, 'locateRepo')
      .mockResolvedValueOnce({ registered: null, exists: false })
      .mockResolvedValue({ registered: null, exists: true })
    vi.spyOn(api, 'createRepo').mockRejectedValueOnce(new ApiError(409, 'repository already initialized'))
    const create = vi.spyOn(api, 'createTask')
    renderWizard()
    await toTargetStep('备份')
    await pickStorage()
    await userEvent.type(await screen.findByLabelText('备份库密码'), 'pw')
    await userEvent.type(screen.getByLabelText('确认密码'), 'pw')
    await next()
    await next()
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    expect(await screen.findByText('该位置已有备份库，请改为连接')).toBeInTheDocument()
    expect(screen.getByText(/检测到已有备份库/)).toBeInTheDocument()
    expect(screen.queryByLabelText('确认密码')).not.toBeInTheDocument()
    expect(create).not.toHaveBeenCalled()
  })

  it('创建时 409 且位置已登记：改为复用并提示', async () => {
    vi.spyOn(api, 'locateRepo')
      .mockResolvedValueOnce({ registered: null, exists: false })
      .mockResolvedValue({ registered: 'r7', exists: true })
    vi.spyOn(api, 'createRepo').mockRejectedValueOnce(new ApiError(409, '该位置已登记'))
    const create = vi.spyOn(api, 'createTask')
    renderWizard()
    await toTargetStep('备份')
    await pickStorage()
    await userEvent.type(await screen.findByLabelText('备份库密码'), 'pw')
    await userEvent.type(screen.getByLabelText('确认密码'), 'pw')
    await next()
    await next()
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    expect(await screen.findByText('该位置已登记备份库，已改为复用')).toBeInTheDocument()
    expect(screen.queryByLabelText('备份库密码')).not.toBeInTheDocument()
    expect(create).not.toHaveBeenCalled()
  })

  it('非 409 的错误即使含 already 字样也只显示原文，不切换模式', async () => {
    vi.spyOn(api, 'locateRepo').mockResolvedValue({ registered: null, exists: false })
    vi.spyOn(api, 'createRepo').mockRejectedValueOnce(new ApiError(500, 'file already closed'))
    renderWizard()
    await toTargetStep('备份')
    await pickStorage()
    await userEvent.type(await screen.findByLabelText('备份库密码'), 'pw')
    await userEvent.type(screen.getByLabelText('确认密码'), 'pw')
    await next()
    await next()
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    expect(await screen.findByText('file already closed')).toBeInTheDocument()
    expect(screen.getByLabelText('确认密码')).toBeInTheDocument()
  })

  it('连接密码错误：停在第 3 步，在密码框下显示错误', async () => {
    vi.spyOn(api, 'locateRepo').mockResolvedValue({ registered: null, exists: true })
    vi.spyOn(api, 'createRepo').mockRejectedValueOnce(new ApiError(400, 'invalid repository password'))
    renderWizard()
    await toTargetStep('备份')
    await pickStorage()
    await userEvent.type(await screen.findByLabelText('备份库密码'), 'bad')
    await next()
    await next()
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    expect(await screen.findByText('invalid repository password')).toBeInTheDocument()
    expect(screen.getByLabelText('备份库密码')).toBeInTheDocument()
  })
})

describe('TaskWizard 新的存储位置', () => {
  it('下拉里选「+ 新的存储位置…」打开弹窗，保存后自动选中', async () => {
    vi.spyOn(api, 'createEndpoint').mockImplementation(async (e) => {
      const saved = { ...e, id: 'e9' }
      endpoints.push(saved)
      return saved
    })
    renderWizard()
    await toTargetStep('镜像')
    await pickStorage('存储位置', '+ 新的存储位置…')
    expect(await screen.findByRole('heading', { name: '新建存储位置' })).toBeInTheDocument()
    await userEvent.type(screen.getByLabelText('名称'), '移动硬盘')
    await userEvent.type(screen.getByLabelText('目录（绝对路径）'), '/mnt/usb')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(screen.getByLabelText('存储位置')).toHaveTextContent('移动硬盘'))
  })

  it('第 2 步选存储位置作为源时同样可以新建', async () => {
    renderWizard()
    await next()
    await userEvent.click(screen.getByRole('radio', { name: '存储位置' }))
    await userEvent.click(await screen.findByLabelText('源存储位置'))
    await screen.findByRole('option', { name: 'NAS' })
    await userEvent.click(screen.getByRole('option', { name: '+ 新的存储位置…' }))
    expect(await screen.findByRole('heading', { name: '新建存储位置' })).toBeInTheDocument()
  })
})

describe('TaskWizard 多个来源', () => {
  it('提交 sourcePaths，忽略空行，且不提供监听', async () => {
    vi.spyOn(api, 'locateRepo').mockResolvedValue({ registered: 'r1', exists: true })
    const create = vi.spyOn(api, 'createTask').mockResolvedValue(createdTask())
    renderWizard()
    await next()
    await userEvent.type(screen.getByLabelText('源路径'), 'D:\\Develop')
    await userEvent.click(screen.getByRole('radio', { name: '本机多个来源' }))
    expect(screen.getByLabelText('来源 1')).toHaveValue('D:\\Develop')
    await userEvent.type(screen.getByLabelText('来源 2'), 'rel')
    expect(screen.getByRole('button', { name: '下一步' })).toBeDisabled()
    await userEvent.clear(screen.getByLabelText('来源 2'))
    await userEvent.type(screen.getByLabelText('来源 2'), 'C:\\a.txt')
    await userEvent.click(screen.getByRole('button', { name: '添加来源' }))
    await next()
    await pickStorage()
    await waitFor(() => expect(screen.getByRole('button', { name: '下一步' })).toBeEnabled())
    await next()
    expect(screen.queryByRole('switch', { name: '文件变化时自动运行' })).not.toBeInTheDocument()
    await next()
    expect(screen.getByLabelText('任务名称')).toHaveValue('备份 Develop 等 2 项 → NAS')
    await userEvent.click(screen.getByRole('button', { name: '创建' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(create.mock.calls[0][0]).toMatchObject({
      sourcePath: '', sourceEndpointId: '', sourcePaths: ['D:\\Develop', 'C:\\a.txt'], watch: false,
    })
  })

  it('镜像不提供多个来源', async () => {
    renderWizard()
    await userEvent.click(screen.getByRole('radio', { name: /^镜像/ }))
    await next()
    expect(screen.queryByRole('radio', { name: '本机多个来源' })).not.toBeInTheDocument()
  })
})
