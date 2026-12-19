import { useEffect, useState, type FormEvent } from 'react'
import { api, type Role, type User } from '../api'
import PasswordField from '../components/PasswordField'
import { ROLE_LABELS, initials, relative, roleLabel, useLoad } from '../format'
import { Icon } from '../icons'
import { useSession } from '../session'

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e))

export default function Users() {
  const session = useSession()
  const { data, error, reload } = useLoad(
    () => (session.isAdmin ? api.users() : Promise.resolve({ items: [] })),
    'users',
    session.isAdmin ? 30000 : false,
  )
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<User>()
  const [notice, setNotice] = useState<string>()

  if (!session.isAdmin) {
    return (
      <>
        <PageHead />
        <div className="card empty">Apenas administradores podem gerenciar usuários.</div>
      </>
    )
  }

  return (
    <>
      <PageHead>
        <button className="primary" onClick={() => setAdding((v) => !v)}>
          {adding ? (
            'Cancelar'
          ) : (
            <>
              <Icon name="plus" size={18} /> Novo usuário
            </>
          )}
        </button>
      </PageHead>

      {adding && (
        <NewUser
          onCreated={(u) => {
            setAdding(false)
            setNotice(`${u.name} já pode entrar com ${u.email}. Passe a senha inicial por um canal seguro.`)
            reload()
          }}
        />
      )}
      {error && <div className="alert">{error}</div>}
      {notice && <div className="notice">{notice}</div>}

      <div className="table-card">
        <table className="users-table">
          <thead>
            <tr>
              <th>Usuário</th>
              <th>Perfil</th>
              <th>Situação</th>
              <th className="hide-sm">Último acesso</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map((u) => (
              <tr
                key={u.id}
                tabIndex={0}
                className={u.active ? undefined : 'inactive'}
                onClick={() => setEditing(u)}
                onKeyDown={(e) => e.key === 'Enter' && setEditing(u)}
              >
                <td>
                  <div className="user-cell">
                    <span className="avatar" aria-hidden>
                      {initials(u.name, u.email)}
                    </span>
                    <div className="min0">
                      <span className="truncate">
                        {u.name}
                        {u.id === session.user.id && <span className="muted"> (você)</span>}
                      </span>
                      <span className="truncate sub-line">{u.email}</span>
                    </div>
                  </div>
                </td>
                <td>
                  <span className={`role role-${u.role}`}>{roleLabel(u.role)}</span>
                </td>
                <td>
                  <span className={`status ${u.active ? 's-processed' : 's-pending'}`}>
                    {u.active ? 'Ativo' : 'Desativado'}
                  </span>
                </td>
                <td className="muted nowrap hide-sm">{u.last_login_at ? relative(u.last_login_at) : 'Nunca entrou'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {editing && (
        <EditUser
          user={editing}
          isSelf={editing.id === session.user.id}
          onClose={() => setEditing(undefined)}
          onSaved={(msg) => {
            setNotice(msg)
            reload()
            if (editing.id === session.user.id) session.refresh()
          }}
        />
      )}
    </>
  )
}

function PageHead({ children }: { children?: React.ReactNode }) {
  return (
    <header className="page-head">
      <div>
        <p className="kicker-row">
          <Icon name="users" size={16} /> Administração
        </p>
        <h1>Usuários</h1>
        <p>
          Quem acessa o painel. Membros trabalham com os documentos; administradores também cuidam das caixas e das
          contas.
        </p>
      </div>
      {children && <div className="actions">{children}</div>}
    </header>
  )
}

function RoleSelect(props: { value: Role; onChange: (r: Role) => void; disabled?: boolean }) {
  return (
    <select value={props.value} onChange={(e) => props.onChange(e.target.value as Role)} disabled={props.disabled}>
      {Object.entries(ROLE_LABELS).map(([k, v]) => (
        <option key={k} value={k}>
          {v}
        </option>
      ))}
    </select>
  )
}

function NewUser({ onCreated }: { onCreated: (u: User) => void }) {
  const [form, setForm] = useState({ name: '', email: '', password: '' })
  const [role, setRole] = useState<Role>('member')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      onCreated(await api.createUser({ ...form, role }))
    } catch (err) {
      setError(errText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="card form" onSubmit={submit}>
      <h2>Novo usuário</h2>
      <div className="form-grid">
        <label>
          Nome
          <input required autoFocus value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
        </label>
        <label>
          E-mail
          <input
            type="email"
            required
            autoComplete="off"
            value={form.email}
            onChange={(e) => setForm({ ...form, email: e.target.value })}
          />
        </label>
        <label>
          Perfil
          <RoleSelect value={role} onChange={setRole} />
        </label>
        <PasswordField
          label="Senha inicial"
          required
          minLength={10}
          autoComplete="new-password"
          value={form.password}
          onChange={(e) => setForm({ ...form, password: e.target.value })}
        />
      </div>
      <p className="hint">
        A pessoa pode trocar a senha depois em “Alterar senha”, no menu da conta. Pelo menos 10 caracteres.
      </p>
      {error && <div className="alert">{error}</div>}
      <div className="actions">
        <button className="primary" disabled={busy}>
          {busy ? 'Criando…' : 'Criar usuário'}
        </button>
      </div>
    </form>
  )
}

function EditUser(props: { user: User; isSelf: boolean; onClose: () => void; onSaved: (msg: string) => void }) {
  const { user, isSelf, onClose, onSaved } = props
  const [name, setName] = useState(user.name)
  const [role, setRole] = useState<Role>(user.role)
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  async function run(body: Parameters<typeof api.updateUser>[1], msg: string) {
    setBusy(true)
    setError(undefined)
    try {
      await api.updateUser(user.id, body)
      onSaved(msg)
      onClose()
    } catch (err) {
      setError(errText(err))
    } finally {
      setBusy(false)
    }
  }

  const changed = name.trim() !== user.name || role !== user.role

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <aside className="drawer" onClick={(e) => e.stopPropagation()} aria-label={`Editar ${user.name}`}>
        <header className="drawer-head">
          <div className="user-cell">
            <span className="avatar lg" aria-hidden>
              {initials(user.name, user.email)}
            </span>
            <div className="min0">
              <h2 className="truncate">{user.name}</h2>
              <p className="muted truncate">{user.email}</p>
            </div>
          </div>
          <button className="square" onClick={onClose} aria-label="Fechar">
            <Icon name="close" size={18} />
          </button>
        </header>

        {error && <div className="alert">{error}</div>}

        <form
          className="auth-form"
          onSubmit={(e) => {
            e.preventDefault()
            run({ name, role }, `Dados de ${name.trim()} atualizados.`)
          }}
        >
          <label>
            Nome
            <input required value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label>
            Perfil
            <RoleSelect value={role} onChange={setRole} disabled={isSelf} />
          </label>
          {isSelf && <p className="field-hint">Só outro administrador pode alterar o seu perfil.</p>}
          <div className="actions">
            <button className="primary" disabled={busy || !changed}>
              Salvar alterações
            </button>
          </div>
        </form>

        <h3>Redefinir senha</h3>
        <form
          className="inline-form"
          onSubmit={(e) => {
            e.preventDefault()
            run({ password }, `Senha de ${user.name} redefinida. As sessões abertas dessa conta foram encerradas.`)
          }}
        >
          <PasswordField
            required
            minLength={10}
            autoComplete="new-password"
            placeholder="Nova senha (mín. 10 caracteres)"
            aria-label="Nova senha"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <button disabled={busy}>
            <Icon name="key" size={16} /> Redefinir
          </button>
        </form>

        {!isSelf && (
          <>
            <h3>Acesso</h3>
            <p className="muted small-text">
              {user.active
                ? 'Desativar encerra as sessões abertas e impede novas entradas. O histórico de auditoria é mantido.'
                : 'Esta conta está desativada e não consegue entrar.'}
            </p>
            <div className="actions">
              <button
                className={user.active ? 'danger' : undefined}
                disabled={busy}
                onClick={() =>
                  run(
                    { active: !user.active },
                    user.active ? `Conta de ${user.name} desativada.` : `Conta de ${user.name} reativada.`,
                  )
                }
              >
                {user.active ? 'Desativar conta' : 'Reativar conta'}
              </button>
            </div>
          </>
        )}
      </aside>
    </div>
  )
}
