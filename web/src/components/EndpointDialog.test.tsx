import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type Endpoint } from '../api'
import { EndpointDialog } from './EndpointDialog'

afterEach(() => vi.restoreAllMocks())

const smb: Endpoint = {
  id: 'e1',
  name: 'nas',
  kind: 'smb',
  path: 'Public/wfs',
  params: { host: 'nas.lan', user: 'bob' },
  secrets: { pass: '******' },
}

const s3: Endpoint = {
  id: 'e2',
  name: 'my-s3',
  kind: 's3',
  path: 'bucket/pre',
  params: { provider: 'AWS', endpoint: 'https://s3.example.com', region: 'us-east-1' },
  secrets: { access_key_id: '******', secret_access_key: '******' },
}

function renderDialog(endpoint?: Endpoint) {
  const onSaved = vi.fn()
  render(<EndpointDialog open onOpenChange={() => {}} endpoint={endpoint} onSaved={onSaved} />)
  return onSaved
}

async function fillSmb() {
  await userEvent.click(screen.getByRole('radio', { name: 'SMB' }))
  await userEvent.type(screen.getByLabelText('主机'), 'nas.lan')
  await userEvent.type(screen.getByLabelText('用户名'), 'bob')
  await userEvent.type(screen.getByLabelText('密码'), 'pw')
}

describe('EndpointDialog', () => {
  it('SMB：测试连接发送当前填写的值，显示成功与 note', async () => {
    const test = vi
      .spyOn(api, 'testEndpoint')
      .mockResolvedValue({ ok: true, error: '', note: '目录尚不存在，首次使用时会自动创建' })
    renderDialog()
    await fillSmb()
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    expect(test).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'smb', params: { host: 'nas.lan', user: 'bob' }, secrets: { pass: 'pw' } }),
    )
    expect(await screen.findByText('连接成功')).toBeInTheDocument()
    expect(screen.getByText('目录尚不存在，首次使用时会自动创建')).toBeInTheDocument()
  })

  it('测试进行中改了字段：迟到的结果被丢弃，不显示连接成功', async () => {
    let resolve!: (v: { ok: boolean; error: string }) => void
    vi.spyOn(api, 'testEndpoint').mockReturnValue(new Promise((r) => (resolve = r)))
    renderDialog()
    await fillSmb()
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    await userEvent.type(screen.getByLabelText('主机'), '2')
    await act(async () => resolve({ ok: true, error: '' }))
    expect(screen.queryByText('连接成功')).not.toBeInTheDocument()
    // 可以针对新配置重新测试
    expect(screen.getByRole('button', { name: '测试连接' })).toBeEnabled()
  })

  it('测试失败：显示原因，保存仍可点，旁边提示连接测试未通过', async () => {
    vi.spyOn(api, 'testEndpoint').mockResolvedValue({ ok: false, error: 'connection refused' })
    const create = vi.spyOn(api, 'createEndpoint').mockResolvedValue({ ...smb, id: 'new' })
    const onSaved = renderDialog()
    await userEvent.type(screen.getByLabelText('名称'), 'nas')
    await fillSmb()
    await userEvent.type(screen.getByLabelText('共享/路径'), 'Public')
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    expect(await screen.findByText(/connection refused/)).toBeInTheDocument()
    expect(screen.getByText('连接测试未通过')).toBeInTheDocument()
    const save = screen.getByRole('button', { name: '保存' })
    expect(save).toBeEnabled()
    await userEvent.click(save)
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ id: 'new' })))
    expect(create).toHaveBeenCalledWith({
      name: 'nas',
      kind: 'smb',
      path: 'Public',
      params: { host: 'nas.lan', user: 'bob' },
      secrets: { pass: 'pw' },
    })
  })

  it('编辑：密码框为 ******；改主机后保存被拒，表单内显示原因', async () => {
    const update = vi
      .spyOn(api, 'updateEndpoint')
      .mockRejectedValue(new ApiError(400, '更改了连接位置，请重新填写密码'))
    const onSaved = renderDialog(smb)
    expect(screen.getByLabelText('密码')).toHaveValue('******')
    const host = screen.getByLabelText('主机')
    await userEvent.clear(host)
    await userEvent.type(host, 'other.lan')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    expect(await screen.findByText('更改了连接位置，请重新填写密码')).toBeInTheDocument()
    expect(update).toHaveBeenCalledWith(
      'e1',
      expect.objectContaining({ params: { host: 'other.lan', user: 'bob' }, secrets: { pass: '******' } }),
    )
    expect(onSaved).not.toHaveBeenCalled()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('编辑 S3 不改动保存：秘密 ****** 原样回传，测试连接带 id', async () => {
    const update = vi.spyOn(api, 'updateEndpoint').mockResolvedValue(s3)
    const test = vi.spyOn(api, 'testEndpoint').mockResolvedValue({ ok: true, error: '' })
    renderDialog(s3)
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    expect(test).toHaveBeenCalledWith(expect.objectContaining({ id: 'e2', kind: 's3' }))
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(update).toHaveBeenCalled())
    const [id, payload] = update.mock.calls[0]
    expect(id).toBe('e2')
    expect(payload.secrets).toEqual({ access_key_id: '******', secret_access_key: '******' })
    expect(payload.path).toBe('bucket/pre')
    expect(payload).not.toHaveProperty('id')
  })

  it('路径浏览用当前未保存的配置（含 id）', async () => {
    const browse = vi.spyOn(api, 'browseEndpoint').mockResolvedValue({ path: 'Public/wfs', entries: [] })
    renderDialog(smb)
    await userEvent.click(screen.getByRole('button', { name: '浏览…' }))
    await waitFor(() =>
      expect(browse).toHaveBeenCalledWith({
        endpoint: expect.objectContaining({ id: 'e1', kind: 'smb', params: { host: 'nas.lan', user: 'bob' } }),
        path: 'Public/wfs',
      }),
    )
  })
})
