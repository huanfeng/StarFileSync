import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { EndpointForm } from './EndpointForm'
import type { Endpoint } from '../api'

const s3: Endpoint = {
  id: 'e1',
  name: 'my-s3',
  kind: 's3',
  path: 'bucket/pre',
  params: { provider: 'AWS', endpoint: 'https://s3.example.com', region: 'us-east-1' },
  secrets: { access_key_id: '******', secret_access_key: '******' },
}

describe('EndpointForm', () => {
  it('编辑时密码框为 ******，不修改提交时原样回传', async () => {
    const onSubmit = vi.fn()
    render(<EndpointForm initial={s3} onSubmit={onSubmit} onCancel={() => {}} />)
    expect(screen.getByLabelText('Secret Access Key')).toHaveValue('******')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    expect(onSubmit).toHaveBeenCalledTimes(1)
    const payload = onSubmit.mock.calls[0][0]
    expect(payload.secrets).toEqual({ access_key_id: '******', secret_access_key: '******' })
    expect(payload.path).toBe('bucket/pre')
  })

  it('webdav 编辑时回传 pass', async () => {
    const onSubmit = vi.fn()
    render(
      <EndpointForm
        initial={{ id: 'e2', name: 'dav', kind: 'webdav', path: 'x', params: { url: 'http://h', user: 'u' }, secrets: { pass: '******' } }}
        onSubmit={onSubmit}
        onCancel={() => {}}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: '保存' }))
    expect(onSubmit.mock.calls[0][0].secrets).toEqual({ pass: '******' })
  })
})
