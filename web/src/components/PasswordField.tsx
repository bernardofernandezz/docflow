import { useId, useState, type InputHTMLAttributes, type ReactNode } from 'react'
import { Icon } from '../icons'

type Props = Omit<InputHTMLAttributes<HTMLInputElement>, 'type'> & {
  /** Visible label. Without it, pass aria-label. */
  label?: string
  hint?: ReactNode
}

/**
 * Password input with a show/hide toggle. It renders its own label so the
 * toggle button stays out of the input's accessible name.
 */
export default function PasswordField({ label, hint, ...input }: Props) {
  const [visible, setVisible] = useState(false)
  const id = useId()
  const hintId = `${id}-hint`
  const field = (
    <span className="password-field">
      <input {...input} id={id} type={visible ? 'text' : 'password'} aria-describedby={hint ? hintId : undefined} />
      <button
        type="button"
        className="reveal"
        onClick={() => setVisible((v) => !v)}
        aria-label={visible ? 'Ocultar senha' : 'Mostrar senha'}
        aria-pressed={visible}
      >
        <Icon name={visible ? 'eyeOff' : 'eye'} size={18} />
      </button>
    </span>
  )
  if (!label && !hint) return field
  return (
    <div className="field">
      {label && <label htmlFor={id}>{label}</label>}
      {field}
      {hint && (
        <span id={hintId} className="field-hint">
          {hint}
        </span>
      )}
    </div>
  )
}
