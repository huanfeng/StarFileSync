import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, type DirListing } from '../api'
import { PathField } from './PathField'
import { PathPicker, type PickerSource } from './PathPicker'

afterEach(() => vi.restoreAllMocks())

const listing = (path: string, names: string[], extra: Partial<DirListing> = {}): DirListing => ({
  path,
  entries: names.map((name) => ({ name, dir: true as const })),
  ...extra,
})

function Picker({ source, initialPath, onPick }: { source: PickerSource; initialPath: string; onPick: (p: string) => void }) {
  return <PathPicker open onOpenChange={() => {}} source={source} initialPath={initialPath} onPick={onPick} />
}

describe('PathPicker', () => {
  it('本机源：含中文与空格的目录可进入，面包屑与选中回填正确', async () => {
    const browse = vi.spyOn(api, 'browseLocal').mockImplementation(async (p) =>
      p === '/src' ? listing('/src', ['中文 目录', 'b']) : listing(p, []),
    )
    const onPick = vi.fn()
    render(<Picker source={{ kind: 'local' }} initialPath="/src" onPick={onPick} />)
    await userEvent.click(await screen.findByRole('button', { name: '中文 目录' }))
    await waitFor(() => expect(browse).toHaveBeenLastCalledWith('/src/中文 目录'))
    const crumbs = screen.getByRole('navigation', { name: '当前路径' })
    expect(within(crumbs).getByRole('button', { name: 'src' })).toBeInTheDocument()
    expect(within(crumbs).getByRole('button', { name: '中文 目录' })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '选择当前目录' }))
    expect(onPick).toHaveBeenCalledWith('/src/中文 目录')
  })

  it('上一级回到父目录；存储位置源用相对路径', async () => {
    const browse = vi.spyOn(api, 'browseEndpoint').mockImplementation(async (b) => listing(b.path, ['x']))
    const onPick = vi.fn()
    render(<Picker source={{ kind: 'endpoint', endpointId: 'e1' }} initialPath="Public/a" onPick={onPick} />)
    await screen.findByRole('button', { name: 'x' })
    expect(browse).toHaveBeenLastCalledWith({ endpointId: 'e1', path: 'Public/a' })
    await userEvent.click(screen.getByRole('button', { name: '上一级' }))
    await waitFor(() => expect(browse).toHaveBeenLastCalledWith({ endpointId: 'e1', path: 'Public' }))
    await userEvent.click(await screen.findByRole('button', { name: 'x' }))
    await userEvent.click(screen.getByRole('button', { name: '选择当前目录' }))
    expect(onPick).toHaveBeenCalledWith('Public/x')
  })

  it('浏览迟迟不返回：显示加载，外部路径输入框仍可手动输入', async () => {
    vi.spyOn(api, 'browseEndpoint').mockReturnValue(new Promise<DirListing>(() => {}))
    function Host() {
      const [v, setV] = useState('')
      return <PathField label="子路径" value={v} onChange={setV} source={{ kind: 'endpoint', endpointId: 'e1' }} />
    }
    render(<Host />)
    await userEvent.click(screen.getByRole('button', { name: '浏览…' }))
    expect(await screen.findByRole('status')).toHaveTextContent('加载中')
    // 加载中也能随时关闭弹窗，回到输入框手输
    await userEvent.click(screen.getByRole('button', { name: '取消' }))
    const input = screen.getByLabelText('子路径')
    await userEvent.type(input, 'backup/手输')
    expect(input).toHaveValue('backup/手输')
  })

  it('浏览出错：显示错误文字，弹窗保持打开', async () => {
    vi.spyOn(api, 'browseEndpoint').mockResolvedValue({ path: '', entries: [], error: 'timeout' })
    const onOpenChange = vi.fn()
    render(
      <PathPicker
        open
        onOpenChange={onOpenChange}
        source={{ kind: 'endpoint', endpointId: 'e1' }}
        initialPath=""
        onPick={() => {}}
      />,
    )
    expect(await screen.findByText(/timeout/)).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(onOpenChange).not.toHaveBeenCalled()
  })

  it('目录不存在：提示首次使用时创建，仍可选择当前目录', async () => {
    vi.spyOn(api, 'browseEndpoint').mockResolvedValue({ path: 'new/dir', entries: [], notFound: true })
    const onPick = vi.fn()
    render(<Picker source={{ kind: 'endpoint', endpointId: 'e1' }} initialPath="new/dir" onPick={onPick} />)
    expect(await screen.findByText('目录不存在，选择后会在首次使用时创建')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '选择当前目录' }))
    expect(onPick).toHaveBeenCalledWith('new/dir')
  })

  it('PathField 的 source 为 null 时浏览按钮禁用', () => {
    render(<PathField label="路径" value="" onChange={() => {}} source={null} />)
    expect(screen.getByRole('button', { name: '浏览…' })).toBeDisabled()
  })
})

describe('PathPicker Windows 盘符', () => {
  it('从盘符列表进入目录，选中反斜杠路径；能回到盘符列表', async () => {
    const browse = vi.spyOn(api, 'browseLocal').mockImplementation(async (p) =>
      listing(p, p === '/' ? ['C:', 'D:'] : p === 'D:\\' ? ['Develop'] : []),
    )
    const onPick = vi.fn()
    render(<Picker source={{ kind: 'local' }} initialPath="" onPick={onPick} />)
    await userEvent.click(await screen.findByRole('button', { name: 'D:' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Develop' }))
    await waitFor(() => expect(browse).toHaveBeenLastCalledWith('D:\\Develop'))
    await userEvent.click(screen.getByRole('button', { name: '选择当前目录' }))
    expect(onPick).toHaveBeenCalledWith('D:\\Develop')
    await userEvent.click(screen.getByRole('button', { name: '上一级' }))
    await waitFor(() => expect(browse).toHaveBeenLastCalledWith('D:\\'))
    await userEvent.click(screen.getByRole('button', { name: '上一级' }))
    await waitFor(() => expect(browse).toHaveBeenLastCalledWith('/'))
  })
})
