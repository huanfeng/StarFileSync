import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api'
import { renderPage } from '../test-utils'
import { Login, Setup } from './Auth'

beforeEach(() => {
  vi.spyOn(api, 'setupStatus').mockResolvedValue({ needsSetup: false })
})

describe('Login', () => {
  it('密码框带 current-password，并含隐藏的 username 字段便于浏览器记住', () => {
    const { container } = renderPage(<Login />)
    expect(screen.getByLabelText('密码')).toHaveAttribute('autocomplete', 'current-password')
    const u = container.querySelector('input[name="username"]')!
    expect(u).toHaveAttribute('autocomplete', 'username')
    expect(u).toHaveValue('admin')
  })

  it('勾选保持登录后 login 收到 remember:true', async () => {
    const login = vi.spyOn(api, 'login').mockResolvedValue({ ok: true })
    renderPage(<Login />)
    await userEvent.type(screen.getByLabelText('密码'), 'secret-pw')
    await userEvent.click(screen.getByLabelText('保持登录（30 天）'))
    await userEvent.click(screen.getByRole('button', { name: '登录' }))
    await waitFor(() => expect(login).toHaveBeenCalledWith('secret-pw', true))
  })

  it('标题上方有 Logo，保持登录提示服务重启后需重新登录', () => {
    const { container } = renderPage(<Login />)
    expect(container.querySelector('svg')).toBeInTheDocument()
    expect(screen.getByText(/服务重启后需重新登录/)).toBeInTheDocument()
  })

  it('默认不保持登录', async () => {
    const login = vi.spyOn(api, 'login').mockResolvedValue({ ok: true })
    renderPage(<Login />)
    await userEvent.type(screen.getByLabelText('密码'), 'secret-pw')
    await userEvent.click(screen.getByRole('button', { name: '登录' }))
    await waitFor(() => expect(login).toHaveBeenCalledWith('secret-pw', false))
  })
})

describe('Setup', () => {
  it('密码框使用 new-password', () => {
    renderPage(<Setup />)
    expect(screen.getByLabelText('密码')).toHaveAttribute('autocomplete', 'new-password')
  })
})
