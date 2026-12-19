import { useCallback, useRef, useState } from 'react'
import { initials, roleLabel } from '../format'
import { useDismiss } from '../hooks'
import { Icon } from '../icons'
import { useSession } from '../session'
import PasswordDialog from './PasswordDialog'

export default function AccountMenu() {
  const { user, signOut } = useSession()
  const [open, setOpen] = useState(false)
  const [changingPassword, setChangingPassword] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const close = useCallback(() => setOpen(false), [])
  useDismiss(box, open, close)

  function openPasswordDialog() {
    setOpen(false)
    setChangingPassword(true)
  }

  return (
    <div className="account" ref={box}>
      {open && (
        <div className="account-menu" role="menu">
          <button role="menuitem" onClick={openPasswordDialog}>
            <Icon name="key" size={18} /> Alterar senha
          </button>
          <button role="menuitem" onClick={signOut}>
            <Icon name="logout" size={18} /> Sair
          </button>
        </div>
      )}
      <button
        className="account-btn"
        onClick={() => setOpen((v) => !v)}
        aria-haspopup="menu"
        aria-expanded={open}
        title={`${user.name} · ${user.email}`}
      >
        <span className="avatar" aria-hidden>
          {initials(user.name, user.email)}
        </span>
        <span className="account-text">
          <strong>{user.name}</strong>
          <span>{roleLabel(user.role)}</span>
        </span>
        <Icon name="more" size={18} className="account-more" />
      </button>
      {changingPassword && <PasswordDialog onClose={() => setChangingPassword(false)} />}
    </div>
  )
}
