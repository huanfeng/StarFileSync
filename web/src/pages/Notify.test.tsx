import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type NotifyChannel } from '../api'
import { Notify } from './Notify'

afterEach(() => vi.restoreAllMocks())

const ch: NotifyChannel = {
  id: 'c1', name: '飞书群', kind: 'feishu', url: 'https://x.example/hook', secret: '******',
  mode: 'throttle', throttleMinutes: 30, digestAt: '', notifyRecovery: true, enabled: true,
}

describe('Notify', () => {
  it('编辑时密钥以 ****** 回传', async () => {
    vi.spyOn(api, 'listNotifyChannels').mockResolvedValue([ch])
    const upd = vi.spyOn(api, 'updateNotifyChannel').mockResolvedValue(ch)
    render(<Notify />)
    await userEvent.click(await screen.findByRole('button', { name: '编辑' }))
    expect(screen.getByLabelText('签名密钥')).toHaveValue('******')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(upd).toHaveBeenCalled())
    const [id, body] = upd.mock.calls[0]
    expect(id).toBe('c1')
    expect(body.secret).toBe('******')
    expect(body.throttleMinutes).toBe(30)
  })

  it('Webhook 不显示密钥，每日汇总显示汇总时间', async () => {
    vi.spyOn(api, 'listNotifyChannels').mockResolvedValue([])
    const create = vi.spyOn(api, 'createNotifyChannel').mockResolvedValue(ch)
    render(<Notify />)
    await userEvent.click(await screen.findByRole('button', { name: '新建渠道' }))
    await userEvent.type(screen.getByLabelText('名称'), 'hook')
    await userEvent.type(screen.getByLabelText('URL'), 'https://h.example/x')
    await userEvent.selectOptions(screen.getByLabelText('类型'), 'webhook')
    expect(screen.queryByLabelText('签名密钥')).not.toBeInTheDocument()
    await userEvent.selectOptions(screen.getByLabelText('通知方式'), 'digest')
    expect(screen.queryByLabelText('节流分钟')).not.toBeInTheDocument()
    await userEvent.type(screen.getByLabelText('汇总时间'), '08:30')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(create).toHaveBeenCalled())
    expect(create.mock.calls[0][0]).toMatchObject({ kind: 'webhook', secret: '', mode: 'digest', digestAt: '08:30' })
  })

  it('发送测试显示成功或错误文本', async () => {
    vi.spyOn(api, 'listNotifyChannels').mockResolvedValue([ch])
    const test = vi.spyOn(api, 'testNotifyChannel')
    test.mockResolvedValueOnce({ ok: true, error: '' }).mockResolvedValueOnce({ ok: false, error: '连接超时' })
    render(<Notify />)
    await userEvent.click(await screen.findByRole('button', { name: '发送测试' }))
    expect(await screen.findByText('测试通知已发送')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '发送测试' }))
    expect(await screen.findByText(/连接超时/)).toBeInTheDocument()
  })
})
