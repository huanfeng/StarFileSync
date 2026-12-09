import * as DialogPrimitive from '@radix-ui/react-dialog'

/** 窄屏侧栏抽屉：左侧滑出改为淡入，不做位移动画 */
export function MobileDrawer({ open, onOpenChange, children }: { open: boolean; onOpenChange: (o: boolean) => void; children: React.ReactNode }) {
  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fade-in fixed inset-0 z-40 bg-black/40" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          className="fade-in fixed inset-y-0 left-0 z-50 w-60 border-r border-border bg-surface outline-none"
        >
          <DialogPrimitive.Title className="sr-only">导航菜单</DialogPrimitive.Title>
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
