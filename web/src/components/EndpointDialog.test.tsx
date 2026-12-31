import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type Endpoint } from '../api'
import { EndpointDialog } from './EndpointDialog'

afterEach(() => vi.restoreAllMocks())

const smb: Endpoint = {
  id: 'e1',
  name: 'nas',
  kind: 'smb',
  path: 'Public/starfilesync',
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
    const browse = vi.spyOn(api, 'browseEndpoint').mockResolvedValue({ path: 'Public/starfilesync', entries: [] })
    renderDialog(smb)
    await userEvent.click(screen.getByRole('button', { name: '浏览…' }))
    await waitFor(() =>
      expect(browse).toHaveBeenCalledWith({
        endpoint: expect.objectContaining({ id: 'e1', kind: 'smb', params: { host: 'nas.lan', user: 'bob' } }),
        path: 'Public/starfilesync',
      }),
    )
  })

  describe('未保存的修改', () => {
    function Host() {
      const [open, setOpen] = useState(true)
      return (
        <>
          <button onClick={() => setOpen(true)}>重新打开</button>
          <EndpointDialog open={open} onOpenChange={setOpen} onSaved={() => {}} />
        </>
      )
    }
    const closed = () => waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    it('没有修改时按 Esc 直接关闭', async () => {
      render(<Host />)
      await userEvent.keyboard('{Escape}')
      await closed()
    })

    it('有修改时 Esc 不关闭；点「取消」先确认，继续编辑保留内容，放弃后重新打开是空表单', async () => {
      render(<Host />)
      await userEvent.type(screen.getByLabelText('名称'), 'nas')
      await userEvent.keyboard('{Escape}')
      expect(screen.getByLabelText('名称')).toHaveValue('nas')

      await userEvent.click(screen.getByRole('button', { name: '取消' }))
      await userEvent.click(await screen.findByRole('button', { name: '继续编辑' }))
      await waitFor(() => expect(screen.getByRole('button', { name: '取消' })).toBeInTheDocument())
      expect(screen.getByLabelText('名称')).toHaveValue('nas')

      await userEvent.click(screen.getByRole('button', { name: '取消' }))
      await userEvent.click(await screen.findByRole('button', { name: '放弃修改' }))
      await closed()
      await userEvent.click(screen.getByRole('button', { name: '重新打开' }))
      expect(await screen.findByLabelText('名称')).toHaveValue('')
    })

    it('表单里的辅助按钮不会触发保存', async () => {
      const create = vi.spyOn(api, 'createEndpoint')
      vi.spyOn(api, 'testEndpoint').mockResolvedValue({ ok: true, error: '' })
      vi.spyOn(api, 'browseLocal').mockResolvedValue({ path: '/', entries: [] })
      render(<Host />)
      await userEvent.type(screen.getByLabelText('名称'), 'nas')
      await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
      await userEvent.click(screen.getByRole('button', { name: '浏览…' }))
      await userEvent.click(await screen.findByRole('button', { name: '选择当前目录' }))
      expect(create).not.toHaveBeenCalled()
    })
  })
})

describe('EndpointDialog SFTP 指纹确认', () => {
  async function fillSftp() {
    await userEvent.click(screen.getByRole('radio', { name: 'SFTP' }))
    await userEvent.type(screen.getByLabelText('主机'), 'nas.lan')
    await userEvent.type(screen.getByLabelText('用户名'), 'bob')
    await userEvent.type(screen.getByLabelText('私钥文件'), '/keys/id')
  }
  const hostKey = { key: 'ssh-ed25519 AAAA', fingerprint: 'SHA256:abc', changed: false }

  it('首次连接显示指纹；信任后带上密钥重新测试，并随保存提交', async () => {
    const test = vi
      .spyOn(api, 'testEndpoint')
      .mockResolvedValueOnce({ ok: false, error: '未确认', hostKey })
      .mockResolvedValueOnce({ ok: true, error: '' })
    const create = vi.spyOn(api, 'createEndpoint').mockResolvedValue({ ...smb, id: 'new' })
    renderDialog()
    await userEvent.type(screen.getByLabelText('名称'), 'nas')
    await fillSftp()
    expect(screen.getByRole('button', { name: '浏览…' })).toBeDisabled()
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    expect(await screen.findByText('SHA256:abc')).toBeInTheDocument()
    expect(test.mock.calls[0][0].params).not.toHaveProperty('host_keys')
    await userEvent.click(screen.getByRole('button', { name: '指纹一致，信任并连接' }))
    expect(await screen.findByText('连接成功')).toBeInTheDocument()
    expect(test.mock.calls[1][0].params.host_keys).toBe('ssh-ed25519 AAAA')
    expect(screen.getByRole('button', { name: '浏览…' })).toBeEnabled()
    await userEvent.type(screen.getByLabelText('服务器上的目录（绝对路径）'), 'share/b')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(create.mock.calls[0][0]).toMatchObject({
      kind: 'sftp',
      path: '/share/b',
      params: { host: 'nas.lan', user: 'bob', key_file: '/keys/id', host_keys: 'ssh-ed25519 AAAA' },
    })
  })

  it('密钥变化时给出警告；改主机后清除已确认的密钥', async () => {
    const test = vi
      .spyOn(api, 'testEndpoint')
      .mockResolvedValue({ ok: false, error: '不符', hostKey: { ...hostKey, changed: true } })
    renderDialog({
      id: 'e3', name: 'sftp', kind: 'sftp', path: '/b', secrets: {},
      params: { host: 'nas.lan', user: 'bob', key_file: '/k', host_keys: 'old' },
    })
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    expect(await screen.findByText(/与之前确认的不一致/)).toBeInTheDocument()
    expect(test.mock.calls[0][0].params.host_keys).toBe('old')
    await userEvent.type(screen.getByLabelText('主机'), '2')
    await userEvent.click(screen.getByRole('button', { name: '测试连接' }))
    await waitFor(() => expect(test).toHaveBeenCalledTimes(2))
    expect(test.mock.calls[1][0].params).not.toHaveProperty('host_keys')
  })
})
