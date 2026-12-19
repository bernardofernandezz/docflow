import { Icon, type IconName } from '../icons'

export default function TypeAvatar({ type, size = 28 }: { type: string; size?: number }) {
  const docType = type || 'outros'
  return (
    <span className={`type-avatar ta-${docType}`} style={{ width: size, height: size }} aria-hidden>
      <Icon name={docType as IconName} size={Math.round(size * 0.58)} />
    </span>
  )
}
