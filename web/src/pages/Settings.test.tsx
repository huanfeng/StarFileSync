import { configureTheme, setTheme, ThemeToggle } from '@star/ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type AppInfo } from '../api'
import { STORAGE_PREFIX } from '../lib/brand'
import { Settings } from './Settings'

beforeEach(() => configureTheme({ storagePrefix: STORAGE_PREFIX }))
afterEach(() => {
  vi.restoreAllMocks()
  setTheme('system')
  localStorage.clear()
})

const info: AppInfo = {
  version: 'v1.2.3',
  nodeName: '家里的NAS',
  dataDir: '/data',
  inDocker: true,
  goVersion: 'go1.24.0',
}

function renderPage(ui: ReactNode = <Settings />) {
  vi.spyOn(api, 'info').mockResolvedValue(info)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      {ui}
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

  it('改密码遇 429 显示中文提示', async () => {
    vi.spyOn(api, 'changePassword').mockRejectedValue(new ApiError(429, 'too many failed attempts, try again later'))
    renderPage()
    const u = userEvent.setup()
    await u.type(screen.getByLabelText('原密码'), 'wrongpass')
    await u.type(screen.getByLabelText('新密码'), 'newpassword1')
    await u.type(screen.getByLabelText('确认新密码'), 'newpassword1')
    await u.click(screen.getByRole('button', { name: '修改密码' }))
    expect(await screen.findByText('尝试次数过多，请稍后再试')).toBeInTheDocument()
  })

  it.each([
    ['a@b', '@'],
    ['a:b', ':'],
    ['a/b', '/'],
  ])('节点名含非法字符 %s 时前端拒绝', async (bad) => {
    const put = vi.spyOn(api, 'putSettings')
    renderPage()
    const u = userEvent.setup()
    await waitFor(() => expect(screen.getByLabelText('节点名称')).toHaveValue('家里的NAS'))
    const input = screen.getByLabelText('节点名称')
    await u.clear(input)
    await u.type(input, bad)
    await u.click(screen.getByRole('button', { name: '保存' }))
    expect(await screen.findByText('节点名称不能包含 @ : / 字符')).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })

  it('节点名超过 64 字符时前端拒绝', async () => {
    const put = vi.spyOn(api, 'putSettings')
    renderPage()
    await waitFor(() => expect(screen.getByLabelText('节点名称')).toHaveValue('家里的NAS'))
    const input = screen.getByLabelText('节点名称')
    fireEvent.change(input, { target: { value: 'a'.repeat(65) } })
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    expect(await screen.findByText('节点名称不能超过 64 个字符')).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })

  it('设置页改主题后侧栏切换按钮随之变化，反之亦然', async () => {
    renderPage(
      <>
        <ThemeToggle />
        <Settings />
      </>,
    )
    const u = userEvent.setup()
    await u.hover(screen.getByRole('button', { name: '切换主题' }))
    expect(await screen.findByRole('tooltip')).toHaveTextContent('跟随系统')
    await u.click(screen.getByRole('radio', { name: '深色' }))
    await u.hover(screen.getByRole('button', { name: '切换主题' }))
    expect(await screen.findByRole('tooltip')).toHaveTextContent('主题:深色')
    // 侧栏切换：深色 → 跟随系统，设置页单选同步
    await u.click(screen.getByRole('button', { name: '切换主题' }))
    expect(screen.getByRole('radio', { name: '跟随系统' })).toBeChecked()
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

  it('选择「跟随系统」后清除已保存的深色并立即生效', async () => {
    setTheme('dark')
    expect(localStorage.getItem('starfilesync-theme')).toBe('dark')
    renderPage()
    const u = userEvent.setup()
    expect(screen.getByRole('radio', { name: '深色' })).toBeChecked()
    await u.click(screen.getByRole('radio', { name: '跟随系统' }))
    expect(screen.getByRole('radio', { name: '跟随系统' })).toBeChecked()
    expect(localStorage.getItem('starfilesync-theme')).toBeNull()
    expect(document.documentElement).not.toHaveClass('dark')
  })

  it('关于卡片显示 info 各字段', async () => {
    renderPage()
    expect(await screen.findByText('v1.2.3')).toBeInTheDocument()
    expect(screen.getByText('/data')).toBeInTheDocument()
    expect(screen.getByText('go1.24.0')).toBeInTheDocument()
    expect(screen.getByText('是')).toBeInTheDocument()
  })
})
