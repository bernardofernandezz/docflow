import { useEffect, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { api } from '../api'
import { Icon } from '../icons'
import PasswordField from './PasswordField'

export default function PasswordDialog({ onClose }: { onClose: () => void }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirm, setConfirm] = useState('')
  const [error, setError] = useState<string>()
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (next !== confirm) {
      setError('A nova senha e a confirmação não conferem.')
      return
    }
    setBusy(true)
    setError(undefined)
    try {
      await api.changePassword(current, next)
      setDone(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return createPortal(
    <div className="modal-backdrop" onMouseDown={onClose}>
      <div
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="pw-title"
        onMouseDown={(e) => e.stopPropagation()}
      >
        <header className="modal-head">
          <h2 id="pw-title">Alterar senha</h2>
          <button className="square" onClick={onClose} aria-label="Fechar">
            <Icon name="close" size={18} />
          </button>
        </header>
        {done ? (
          <>
            <div className="notice">Senha alterada. Suas sessões em outros dispositivos foram encerradas.</div>
            <div className="actions end">
              <button className="primary" onClick={onClose} autoFocus>
                Concluir
              </button>
            </div>
          </>
        ) : (
          <form className="auth-form" onSubmit={submit}>
            {error && (
              <div className="alert" role="alert">
                {error}
              </div>
            )}
            <PasswordField
              label="Senha atual"
              autoComplete="current-password"
              required
              autoFocus
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
            />
            <PasswordField
              label="Nova senha"
              hint="Pelo menos 10 caracteres."
              autoComplete="new-password"
              required
              minLength={10}
              value={next}
              onChange={(e) => setNext(e.target.value)}
            />
            <PasswordField
              label="Repita a nova senha"
              autoComplete="new-password"
              required
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
            <div className="actions end">
              <button type="button" onClick={onClose}>
                Cancelar
              </button>
              <button className="primary" disabled={busy}>
                {busy ? 'Salvando…' : 'Salvar nova senha'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>,
    document.body,
  )
}
