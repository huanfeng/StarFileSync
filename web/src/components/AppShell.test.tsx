import { configureTheme, setTheme } from '@star/ui'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api'
import { renderPage } from '../test-utils'
import { STORAGE_PREFIX } from '../lib/brand'
import { AppShell } from './AppShell'

beforeEach(() => {
  localStorage.clear()
  configureTheme({ storagePrefix: STORAGE_PREFIX })
  setTheme('system')
  document.documentElement.classList.remove('dark')
  vi.spyOn(api, 'listTasks').mockResolvedValue([])
  vi.spyOn(api, 'info').mockResolvedValue({ version: 'v1.2.3', nodeName: 'n', dataDir: '/d', inDocker: false, goVersion: 'go1' })
})

function setup(path = '/runs') {
  return renderPage(
    <Routes>
      <Route element={<AppShell />}>
        <Route path="*" element={<div>内容</div>} />
      </Route>
    </Routes>,
    path,
  )
}

describe('AppShell', () => {
  it('侧栏依次显示 7 个导航项，且数据/设置分组标题按序出现', async () => {
    setup()
    await screen.findByText('内容')
    const nav = screen.getByRole('navigation')
    const labels = Array.from(nav.querySelectorAll('a')).map((a) => a.textContent)
    expect(labels).toEqual(['概览', '任务', '运行记录', '备份库', '存储位置', '通知渠道', '系统设置'])
    // 每组依次为：分组标题（第一组没有）+ 导航项
    const groups = Array.from(nav.children).map((g) => Array.from(g.children).map((e) => e.textContent))
    expect(groups).toEqual([
      ['概览', '任务', '运行记录'],
      ['数据', '备份库'],
      ['设置', '存储位置', '通知渠道', '系统设置'],
    ])
  })

  it('当前路由项带 aria-current', async () => {
    setup('/runs')
    await screen.findByText('内容')
    const nav = screen.getByRole('navigation')
    const cur = nav.querySelectorAll('[aria-current="page"]')
    expect(cur).toHaveLength(1)
    expect(cur[0].textContent).toBe('运行记录')
  })

  it('主题按 跟随系统 → 浅色 → 深色 循环，深色写入 localStorage', async () => {
    setup()
    await screen.findByText('内容')
    const btn = () => screen.getAllByRole('button', { name: '切换主题' })[0]
    await userEvent.click(btn())
    expect(localStorage.getItem('starfilesync-theme')).toBe('light')
    await userEvent.click(btn())
    await waitFor(() => expect(document.documentElement.classList.contains('dark')).toBe(true))
    expect(localStorage.getItem('starfilesync-theme')).toBe('dark')
    await userEvent.click(btn())
    expect(localStorage.getItem('starfilesync-theme')).toBeNull()
  })

  it('侧栏显示 info 返回的版本号', async () => {
    setup()
    expect(await screen.findByText('v1.2.3')).toBeInTheDocument()
  })

  it('退出需确认：取消不调用 logout，确认才调用', async () => {
    const logout = vi.spyOn(api, 'logout').mockResolvedValue(undefined)
    setup()
    await screen.findByText('内容')
    await userEvent.click(screen.getAllByRole('button', { name: /退出登录/ })[0])
    expect(await screen.findByText('确定退出登录？')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '取消' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(logout).not.toHaveBeenCalled()
    await userEvent.click(screen.getAllByRole('button', { name: /退出登录/ })[0])
    await userEvent.click(await screen.findByRole('button', { name: '退出' }))
    await waitFor(() => expect(logout).toHaveBeenCalledTimes(1))
  })
})
