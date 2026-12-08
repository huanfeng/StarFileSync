import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { RepoForm } from './RepoForm'

const endpoints = [{ id: 'e1', name: 'local1', kind: 'local' as const, path: '/data', params: {}, secrets: {} }]

describe('RepoForm', () => {
  it('新建模式未勾选确认时提交按钮禁用', async () => {
    render(<RepoForm endpoints={endpoints} onSubmit={() => {}} onCancel={() => {}} />)
    expect(screen.getByText('仓库密码丢失将无法恢复数据')).toBeInTheDocument()
    const submit = screen.getByRole('button', { name: '创建仓库' })
    expect(submit).toBeDisabled()
    await userEvent.click(screen.getByLabelText(/我已妥善保管/))
    expect(submit).toBeEnabled()
  })

  it('连接已有模式无需确认', async () => {
    render(<RepoForm endpoints={endpoints} onSubmit={() => {}} onCancel={() => {}} />)
    await userEvent.click(screen.getByLabelText('连接已有'))
    expect(screen.getByRole('button', { name: '连接仓库' })).toBeEnabled()
  })
})
