import { Logo as StarLogo } from '@star/ui'
import { APP_NAME, LOGO_GLYPH } from '../lib/brand'

export function Logo({ className, withText = true }: { className?: string; withText?: boolean }) {
  return <StarLogo name={APP_NAME} glyph={LOGO_GLYPH} className={className} withText={withText} />
}
