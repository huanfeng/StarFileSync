import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { ConfirmProvider, useConfirm } from './confirm'

function Harness({ onResult }: { onResult: (v: boolean) => void }) {
  const confirm = useConfirm()
  return <button onClick={async () => onResult(await confirm({ title: '删除任务？', description: '不可恢复' }))}>触发</button>
}

function setup() {
  const results: boolean[] = []
  render(
    <ConfirmProvider>
      <Harness onResult={(v) => results.push(v)} />
    </ConfirmProvider>,
  )
  return results
}

describe('useConfirm', () => {
  it('显示标题，点确认 resolve true', async () => {
    const r = setup()
    await userEvent.click(screen.getByText('触发'))
    expect(await screen.findByText('删除任务？')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '确认' }))
    await screen.findByText('触发')
    expect(r).toEqual([true])
    expect(screen.queryByText('删除任务？')).not.toBeInTheDocument()
  })

  it('点取消 resolve false', async () => {
    const r = setup()
    await userEvent.click(screen.getByText('触发'))
    await userEvent.click(await screen.findByRole('button', { name: '取消' }))
    expect(r).toEqual([false])
  })

  it('Esc resolve false', async () => {
    const r = setup()
    await userEvent.click(screen.getByText('触发'))
    await screen.findByText('删除任务？')
    await userEvent.keyboard('{Escape}')
    expect(r).toEqual([false])
  })
})
