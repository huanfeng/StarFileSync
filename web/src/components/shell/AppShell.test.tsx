import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api'
import { AppShell } from './AppShell'

beforeEach(() => {
  localStorage.clear()
  document.documentElement.classList.remove('dark')
  vi.spyOn(api, 'listTasks').mockResolvedValue([])
})

function setup(path = '/runs') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route element={<AppShell />}>
          <Route path="*" element={<div>内容</div>} />
        </Route>
      </Routes>
    </MemoryRouter>,
  )
}

describe('AppShell', () => {
  it('侧栏依次显示 7 个导航项', async () => {
    setup()
    await screen.findByText('内容')
    const nav = screen.getByRole('navigation', { name: '主导航' })
    const labels = Array.from(nav.querySelectorAll('a')).map((a) => a.textContent)
    expect(labels).toEqual(['概览', '任务', '版本浏览', '运行记录', '存储位置', '备份库', '通知'])
  })

  it('当前路由项带 aria-current', async () => {
    setup('/runs')
    await screen.findByText('内容')
    const nav = screen.getByRole('navigation', { name: '主导航' })
    const cur = nav.querySelectorAll('[aria-current="page"]')
    expect(cur).toHaveLength(1)
    expect(cur[0].textContent).toBe('运行记录')
  })

  it('点击主题切换翻转 dark 类并写入 localStorage', async () => {
    setup()
    await screen.findByText('内容')
    const before = document.documentElement.classList.contains('dark')
    await userEvent.click(screen.getAllByRole('button', { name: '切换主题' })[0])
    await waitFor(() => expect(document.documentElement.classList.contains('dark')).toBe(!before))
    expect(localStorage.getItem('wfs-theme')).toBe(before ? 'light' : 'dark')
  })
})
