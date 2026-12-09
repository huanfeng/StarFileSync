import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError, type Endpoint } from '../api'
import { ConfirmProvider } from '../components/ui/confirm'
import { TooltipProvider } from '../components/ui/tooltip'
import { Storage } from './Storage'

afterEach(() => vi.restoreAllMocks())

const nas: Endpoint = {
  id: 'e1',
  name: 'NAS',
  kind: 'smb',
  path: 'Public/wfs',
  params: { host: 'nas.lan', user: 'bob' },
  secrets: { pass: '******' },
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <TooltipProvider>
        <ConfirmProvider>
          <Storage />
        </ConfirmProvider>
      </TooltipProvider>
    </QueryClientProvider>,
  )
}

describe('Storage', () => {
  it('列出位置摘要与使用者；删除被拒时显示后端原因', async () => {
    vi.spyOn(api, 'listEndpoints').mockResolvedValue([nas])
    vi.spyOn(api, 'listTasks').mockResolvedValue([
      {
        id: 't1',
        name: '照片镜像',
        mode: 'mirror',
        sourceEndpointId: '',
        sourcePath: '/photos',
        targetRepoIds: [],
        mirrorTargets: [{ endpointId: 'e1', subPath: 'photos' }],
        mirror: { deleteMinFiles: 50, deleteRatio: 0.1, trashDays: 0 },
        watch: false,
        schedule: { kind: 'manual' },
        excludes: [],
        retention: null,
        enabled: true,
      },
    ])
    vi.spyOn(api, 'listRepos').mockResolvedValue([
      { id: 'r1', name: '文档库', endpointId: 'e1', subPath: 'wfs-backup', maintainer: true, createdAt: '', retentionWarning: false },
    ])
    vi.spyOn(api, 'deleteEndpoint').mockRejectedValue(new ApiError(409, '仍被任务「照片镜像」使用'))
    renderPage()
    const row = (await screen.findByText('NAS')).closest('tr')!
    expect(within(row).getByText('smb://nas.lan/Public/wfs')).toBeInTheDocument()
    expect(await within(row).findByText('任务：照片镜像')).toBeInTheDocument()
    expect(within(row).getByText('备份库：文档库')).toBeInTheDocument()

    await userEvent.click(within(row).getByRole('button', { name: '删除' }))
    await userEvent.click(await screen.findByRole('button', { name: '删除' }))
    expect(await screen.findByText(/仍被任务「照片镜像」使用/)).toBeInTheDocument()
  })
})
