import { PageHeader } from '../components/ui'

export function Placeholder({ title }: { title: string }) {
  return (
    <>
      <PageHeader title={title} />
      <p className="text-sm text-gray-500">即将推出</p>
    </>
  )
}
