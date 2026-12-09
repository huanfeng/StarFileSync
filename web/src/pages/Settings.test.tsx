import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type AppInfo } from '../api'
import * as theme from '../lib/theme'
import { Settings } from './Settings'

afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
})

const info: AppInfo = {
  version: 'v1.2.3',
  nodeName: '家里的NAS',
  dataDir: '/data',
  inDocker: true,
  goVersion: 'go1.24.0',
}

function renderPage() {
  vi.spyOn(api, 'info').mockResolvedValue(info)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <Settings />
    </QueryClientProvider>,
  )
}

describe('Settings', () => {
  it('两次新密码不一致时修改按钮禁用', async () => {
    renderPage()
    const u = userEvent.setup()
    await u.type(screen.getByLabelText('原密码'), 'oldpassword')
    await u.type(screen.getByLabelText('新密码'), 'newpassword1')
    await u.type(screen.getByLabelText('确认新密码'), 'newpassword2')
    expect(screen.getByRole('button', { name: '修改密码' })).toBeDisabled()
  })

  it('修改密码成功调用 changePassword', async () => {
    const spy = vi.spyOn(api, 'changePassword').mockResolvedValue({ ok: true })
    renderPage()
    const u = userEvent.setup()
    await u.type(screen.getByLabelText('原密码'), 'oldpassword')
    await u.type(screen.getByLabelText('新密码'), 'newpassword1')
    await u.type(screen.getByLabelText('确认新密码'), 'newpassword1')
    await u.click(screen.getByRole('button', { name: '修改密码' }))
    await waitFor(() => expect(spy).toHaveBeenCalledWith('oldpassword', 'newpassword1'))
  })

  it('新密码少于 8 位时给出提示且不调用接口', async () => {
    const spy = vi.spyOn(api, 'changePassword')
    renderPage()
    const u = userEvent.setup()
    await u.type(screen.getByLabelText('原密码'), 'oldpassword')
    await u.type(screen.getByLabelText('新密码'), 'short')
    await u.type(screen.getByLabelText('确认新密码'), 'short')
    await u.click(screen.getByRole('button', { name: '修改密码' }))
    expect(await screen.findByText('密码至少 8 位')).toBeInTheDocument()
    expect(spy).not.toHaveBeenCalled()
  })

  it('后端 400 时显示错误文字', async () => {
    vi.spyOn(api, 'changePassword').mockRejectedValue(new ApiError(400, '原密码不正确'))
    renderPage()
    const u = userEvent.setup()
    await u.type(screen.getByLabelText('原密码'), 'wrongpass')
    await u.type(screen.getByLabelText('新密码'), 'newpassword1')
    await u.type(screen.getByLabelText('确认新密码'), 'newpassword1')
    await u.click(screen.getByRole('button', { name: '修改密码' }))
    expect(await screen.findByText('原密码不正确')).toBeInTheDocument()
  })

  it('保存节点名调用 putSettings 并刷新 info', async () => {
    const put = vi.spyOn(api, 'putSettings').mockResolvedValue({ nodeName: '新名字' })
    renderPage()
    const u = userEvent.setup()
    await waitFor(() => expect(screen.getByLabelText('节点名称')).toHaveValue('家里的NAS'))
    const input = screen.getByLabelText('节点名称')
    await u.clear(input)
    await u.type(input, '新名字')
    const calls = vi.mocked(api.info).mock.calls.length
    await u.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith({ nodeName: '新名字' }))
    await waitFor(() => expect(vi.mocked(api.info).mock.calls.length).toBeGreaterThan(calls))
  })

  it('选择「跟随系统」调用 setTheme(system)', async () => {
    localStorage.setItem('wfs-theme', 'dark')
    const spy = vi.spyOn(theme, 'setTheme').mockImplementation(() => {})
    renderPage()
    const u = userEvent.setup()
    await u.click(screen.getByRole('radio', { name: '跟随系统' }))
    expect(spy).toHaveBeenCalledWith('system')
  })

  it('关于卡片显示 info 各字段', async () => {
    renderPage()
    expect(await screen.findByText('v1.2.3')).toBeInTheDocument()
    expect(screen.getByText('/data')).toBeInTheDocument()
    expect(screen.getByText('go1.24.0')).toBeInTheDocument()
    expect(screen.getByText('是')).toBeInTheDocument()
  })
})
