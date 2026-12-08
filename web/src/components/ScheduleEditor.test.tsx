import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ScheduleEditor } from './ScheduleEditor'

describe('ScheduleEditor', () => {
  it('选择「每周」后输出 weekly 默认值', async () => {
    const onChange = vi.fn()
    render(<ScheduleEditor value={{ kind: 'manual' }} onChange={onChange} />)
    await userEvent.selectOptions(screen.getByLabelText('调度方式'), '每周')
    expect(onChange).toHaveBeenLastCalledWith({ kind: 'weekly', weekday: 0, at: '04:00' })
  })
})
