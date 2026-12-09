import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { RepoForm } from './RepoForm'

const endpoints = [{ id: 'e1', name: 'local1', kind: 'local' as const, path: '/data', params: {}, secrets: {} }]

describe('RepoForm（新建 / 连接备份库）', () => {
  it('名称和密码未填时「连接」禁用；填写后以 connect 模式提交', async () => {
    const onSubmit = vi.fn()
    render(<RepoForm open onOpenChange={() => {}} endpoints={endpoints} onSubmit={onSubmit} />)
    await userEvent.click(screen.getByRole('radio', { name: '连接已有' }))
    const submit = screen.getByRole('button', { name: '连接备份库' })
    expect(submit).toBeDisabled()
    await userEvent.type(screen.getByLabelText('名称'), ' 旧库 ')
    await userEvent.type(screen.getByLabelText('子路径'), 'old/repo')
    await userEvent.type(screen.getByLabelText('备份库密码'), 'pw')
    expect(submit).toBeEnabled()
    await userEvent.click(submit)
    expect(onSubmit).toHaveBeenCalledWith({ name: '旧库', endpointId: 'e1', subPath: 'old/repo', password: 'pw', mode: 'connect' })
  })

  it('新建模式：以 create 提交，并提示密码丢失无法恢复', async () => {
    const onSubmit = vi.fn()
    render(<RepoForm open onOpenChange={() => {}} endpoints={endpoints} onSubmit={onSubmit} />)
    expect(screen.getByText(/密码丢失无法恢复/)).toBeInTheDocument()
    await userEvent.type(screen.getByLabelText('名称'), '新库')
    await userEvent.type(screen.getByLabelText('备份库密码'), 'pw')
    await userEvent.type(screen.getByLabelText('确认密码'), 'pw')
    await userEvent.click(screen.getByRole('button', { name: '新建备份库' }))
    expect(onSubmit).toHaveBeenCalledWith({ name: '新库', endpointId: 'e1', subPath: '', password: 'pw', mode: 'create' })
  })

  it('新建模式：两次密码不一致时禁止提交', async () => {
    render(<RepoForm open onOpenChange={() => {}} endpoints={endpoints} onSubmit={() => {}} />)
    await userEvent.type(screen.getByLabelText('名称'), '新库')
    await userEvent.type(screen.getByLabelText('备份库密码'), 'pw')
    await userEvent.type(screen.getByLabelText('确认密码'), 'px')
    expect(screen.getByText('两次输入的密码不一致')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '新建备份库' })).toBeDisabled()
  })

  it('没有存储位置时提示先创建，且不能提交', () => {
    render(<RepoForm open onOpenChange={() => {}} endpoints={[]} onSubmit={() => {}} />)
    expect(screen.getByText(/请先创建存储位置/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '新建备份库' })).toBeDisabled()
  })

  it('显示后端返回的错误', () => {
    render(<RepoForm open onOpenChange={() => {}} endpoints={endpoints} onSubmit={() => {}} error="密码不正确" />)
    expect(screen.getByRole('alert')).toHaveTextContent('密码不正确')
  })
})
