import { DISCARD_CONFIRM, useConfirm } from '@star/ui'
import { useState } from 'react'

/** 对话框每次打开得到一个新的编号：用作内容组件的 key，让表单从初始值开始；关闭动画期间编号不变，内容不闪 */
export function useDialogSession(open: boolean): number {
  const [state, setState] = useState({ open, session: 0 })
  if (state.open !== open) {
    // 渲染期间调整（见 React「根据 props 调整 state」）
    const next = { open, session: open ? state.session + 1 : state.session }
    setState(next)
    return next.session
  }
  return state.session
}

/** 表单对话框的「取消」：有未保存的修改时先确认，与 starui Dialog 的「X」一致 */
export function useDiscardGuard(dirty: boolean, onClose: () => void) {
  const { confirm: ask, confirmNode } = useConfirm()
  async function cancel() {
    if (!dirty || (await ask(DISCARD_CONFIRM))) onClose()
  }
  return { cancel, confirmNode }
}
