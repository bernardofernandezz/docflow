import { useState, type FormEvent } from 'react'
import { ApiError, api, type Me } from '../api'
import PasswordField from '../components/PasswordField'

const MIN_PASSWORD = 10

function message(e: unknown) {
  return e instanceof Error ? e.message : String(e)
}

function AuthFrame(props: { title: string; lead: string; children: React.ReactNode }) {
  return (
    <div className="auth">
      <div className="auth-card">
        <div className="auth-brand">
          <img src="/favicon.svg" alt="" width={40} height={40} />
          <div>
            <strong>DocFlow</strong>
            <span>Automação de documentos</span>
          </div>
        </div>
        <h1>{props.title}</h1>
        <p className="auth-lead">{props.lead}</p>
        {props.children}
      </div>
    </div>
  )
}

export function Login(props: { notice?: string; onSignedIn: (me: Me) => void }) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      props.onSignedIn(await api.login(email, password))
    } catch (err) {
      setError(message(err))
      setPassword('')
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthFrame title="Entrar" lead="Acesse o painel com o e-mail e a senha da sua conta.">
      {props.notice && !error && <div className="notice-info">{props.notice}</div>}
      {error && (
        <div className="alert" role="alert">
          {error}
        </div>
      )}
      <form className="auth-form" onSubmit={submit}>
        <label>
          E-mail
          <input
            type="email"
            autoComplete="username"
            required
            autoFocus
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </label>
        <PasswordField
          label="Senha"
          autoComplete="current-password"
          required
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        <button className="primary" disabled={busy}>
          {busy ? 'Entrando…' : 'Entrar'}
        </button>
      </form>
      <p className="auth-foot">Esqueceu a senha? Um administrador pode definir uma nova para você.</p>
    </AuthFrame>
  )
}

export function Setup(props: { onSignedIn: (me: Me) => void; onAlreadyDone: () => void }) {
  const [form, setForm] = useState({ name: '', email: '', password: '', confirm: '' })
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const set = (k: keyof typeof form) => (e: React.ChangeEvent<HTMLInputElement>) =>
    setForm((f) => ({ ...f, [k]: e.target.value }))

  async function submit(e: FormEvent) {
    e.preventDefault()
    if ([...form.password].length < MIN_PASSWORD) {
      setError(`A senha precisa ter pelo menos ${MIN_PASSWORD} caracteres.`)
      return
    }
    if (form.password !== form.confirm) {
      setError('As senhas não conferem.')
      return
    }
    setBusy(true)
    setError(undefined)
    try {
      props.onSignedIn(await api.setup({ name: form.name, email: form.email, password: form.password }))
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) props.onAlreadyDone()
      else setError(message(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthFrame
      title="Configure o DocFlow"
      lead="Crie a conta de administrador. Depois você convida o restante da equipe pela página Usuários."
    >
      {error && (
        <div className="alert" role="alert">
          {error}
        </div>
      )}
      <form className="auth-form" onSubmit={submit}>
        <label>
          Nome
          <input autoComplete="name" required autoFocus value={form.name} onChange={set('name')} />
        </label>
        <label>
          E-mail
          <input type="email" autoComplete="username" required value={form.email} onChange={set('email')} />
        </label>
        <PasswordField
          label="Senha"
          hint={`Pelo menos ${MIN_PASSWORD} caracteres. Uma frase curta é mais fácil de lembrar.`}
          autoComplete="new-password"
          required
          minLength={MIN_PASSWORD}
          value={form.password}
          onChange={set('password')}
        />
        <PasswordField
          label="Repita a senha"
          autoComplete="new-password"
          required
          value={form.confirm}
          onChange={set('confirm')}
        />
        <button className="primary" disabled={busy}>
          {busy ? 'Criando conta…' : 'Criar conta e entrar'}
        </button>
      </form>
    </AuthFrame>
  )
}
