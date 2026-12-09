import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import type { Endpoint, Repo } from '../api'
import { TaskForm } from './TaskForm'

const repos: Repo[] = [
  { id: 'r1', name: '仓库1', endpointId: 'e1', subPath: '', maintainer: true, createdAt: '', retentionWarning: false },
]
const endpoints: Endpoint[] = [
  { id: 'e1', name: '本地盘', kind: 'local', path: '/data', params: {}, secrets: {} },
  { id: 'e2', name: 'NAS', kind: 'webdav', path: '/', params: {}, secrets: {} },
]

function setup(onSubmit = vi.fn()) {
  render(<TaskForm repos={repos} endpoints={endpoints} onSubmit={onSubmit} onCancel={() => {}} />)
  return onSubmit
}

describe('TaskForm', () => {
  it('选择镜像后提交 mirrorTargets，且没有 targetRepoIds', async () => {
    const onSubmit = setup()
    await userEvent.type(screen.getByLabelText('名称'), '镜像任务')
    await userEvent.type(screen.getByLabelText('源路径'), '/src')
    await userEvent.click(screen.getByLabelText('镜像'))
    await userEvent.selectOptions(screen.getByLabelText('镜像目标端点 1'), 'e2')
    await userEvent.type(screen.getByLabelText('镜像目标子路径 1'), 'bak')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    expect(onSubmit).toHaveBeenCalledTimes(1)
    const got = onSubmit.mock.calls[0][0]
    expect(got.mode).toBe('mirror')
    expect(got.mirrorTargets).toEqual([{ endpointId: 'e2', subPath: 'bak' }])
    expect('targetRepoIds' in got).toBe(false)
    expect('retention' in got).toBe(false)
    expect(got.mirror).toEqual({ deleteMinFiles: 50, deleteRatio: 0.1, trashDays: 0 })
  })

  it('删除防护的最少文件数输入至少为 1（0 会被后端当作默认值 50）', async () => {
    setup()
    await userEvent.click(screen.getByLabelText('镜像'))
    expect(screen.getByLabelText('至少 N 个文件')).toHaveAttribute('min', '1')
  })

  it('删除防护百分比转换为比例', async () => {
    const onSubmit = setup()
    await userEvent.type(screen.getByLabelText('名称'), 'm')
    await userEvent.type(screen.getByLabelText('源路径'), '/src')
    await userEvent.click(screen.getByLabelText('镜像'))
    await userEvent.selectOptions(screen.getByLabelText('镜像目标端点 1'), 'e1')
    const pct = screen.getByLabelText('且超过 X%')
    await userEvent.clear(pct)
    await userEvent.type(pct, '25')
    await userEvent.type(screen.getByLabelText('回收站保留天数'), '7')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    const got = onSubmit.mock.calls[0][0]
    expect(got.mirror.deleteRatio).toBeCloseTo(0.25)
    expect(got.mirror.trashDays).toBe(7)
  })

  it('编辑已有镜像任务时 deleteRatio 0.25 回显为 25', () => {
    render(
      <TaskForm
        repos={repos}
        endpoints={endpoints}
        onSubmit={() => {}}
        onCancel={() => {}}
        initial={{
          id: 't1', name: 'm', mode: 'mirror', sourceEndpointId: '', sourcePath: '/src',
          targetRepoIds: [], mirrorTargets: [{ endpointId: 'e1', subPath: '' }],
          mirror: { deleteMinFiles: 50, deleteRatio: 0.25, trashDays: 0 }, watch: false,
          schedule: { kind: 'manual' }, excludes: [], retention: null, enabled: true,
        }}
      />,
    )
    expect(screen.getByLabelText('且超过 X%')).toHaveValue(25)
  })

  it('备份模式提交 targetRepoIds，没有 mirrorTargets', async () => {
    const onSubmit = setup()
    await userEvent.type(screen.getByLabelText('名称'), 'b')
    await userEvent.type(screen.getByLabelText('源路径'), '/src')
    await userEvent.click(screen.getByLabelText('仓库1'))
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    const got = onSubmit.mock.calls[0][0]
    expect(got.mode).toBe('backup')
    expect(got.targetRepoIds).toEqual(['r1'])
    expect('mirrorTargets' in got).toBe(false)
  })

  it('来源为端点时不显示监听开关，本机源显示', async () => {
    setup()
    expect(screen.getByLabelText('监听本机变化')).toBeInTheDocument()
    await userEvent.click(screen.getByLabelText('端点'))
    expect(screen.queryByLabelText('监听本机变化')).not.toBeInTheDocument()
    expect(screen.getByLabelText('来源端点')).toBeInTheDocument()
  })

  it('端点源提交 sourceEndpointId 且 watch 为 false', async () => {
    const onSubmit = setup()
    await userEvent.type(screen.getByLabelText('名称'), 'b')
    await userEvent.click(screen.getByLabelText('监听本机变化'))
    await userEvent.click(screen.getByLabelText('端点'))
    await userEvent.selectOptions(screen.getByLabelText('来源端点'), 'e2')
    await userEvent.type(screen.getByLabelText('源路径'), 'docs')
    await userEvent.click(screen.getByLabelText('仓库1'))
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    const got = onSubmit.mock.calls[0][0]
    expect(got.sourceEndpointId).toBe('e2')
    expect(got.sourcePath).toBe('docs')
    expect(got.watch).toBe(false)
  })
})
