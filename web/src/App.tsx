import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ApiError, api, setUnauthorizedHandler, type Me, type Stats } from './api'
import PasswordDialog from './components/PasswordDialog'
import Upload from './components/Upload'
import { firstName, initials, relative, roleLabel, useLoad } from './format'
import { Icon, type IconName } from './icons'
import { ROUTE_LABELS, href, navigate, parseHash, type Location, type Route } from './nav'
import Audit from './pages/Audit'
import Dashboard from './pages/Dashboard'
import Documents from './pages/Documents'
import Mailboxes from './pages/Mailboxes'
import { Login, Setup } from './pages/SignIn'
import Users from './pages/Users'
import { SessionContext, useSession, type Session } from './session'

function readCollapsed() {
  try {
    return localStorage.getItem('docflow:sidebar') === 'collapsed'
  } catch {
    return false
  }
}

type AuthState =
  | { kind: 'loading' }
  | { kind: 'error'; message: string }
  | { kind: 'setup' }
  | { kind: 'login'; notice?: string }
  | { kind: 'in'; me: Me }

/** Works out which screen to show: the app, the login, or the first-run setup. */
async function resolveAuth(): Promise<AuthState> {
  try {
    return { kind: 'in', me: await api.me() }
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 401) {
      return { kind: 'error', message: 'Não foi possível falar com o servidor do DocFlow.' }
    }
  }
  try {
    const { needed } = await api.setupNeeded()
    return needed ? { kind: 'setup' } : { kind: 'login' }
  } catch {
    return { kind: 'login' }
  }
}

export default function App() {
  const [auth, setAuth] = useState<AuthState>({ kind: 'loading' })

  const boot = useCallback(() => {
    resolveAuth().then(setAuth)
  }, [])

  useEffect(() => {
    let live = true
    resolveAuth().then((a) => live && setAuth(a))
    return () => {
      live = false
    }
  }, [])

  // Any request that finds the session gone (expired, revoked, password reset)
  // sends the user back to the login screen.
  useEffect(() => {
    setUnauthorizedHandler(() =>
      setAuth((a) => (a.kind === 'in' ? { kind: 'login', notice: 'Sua sessão terminou. Entre novamente.' } : a)),
    )
    return () => setUnauthorizedHandler(undefined)
  }, [])

  const signOut = useCallback(async () => {
    try {
      await api.logout()
    } finally {
      setAuth({ kind: 'login', notice: 'Você saiu do DocFlow.' })
    }
  }, [])

  const refresh = useCallback(() => {
    api.me().then(
      (me) => setAuth({ kind: 'in', me }),
      () => {},
    )
  }, [])

  const session = useMemo<Session | null>(
    () => (auth.kind === 'in' ? { ...auth.me, isAdmin: auth.me.user.role === 'admin', signOut, refresh } : null),
    [auth, signOut, refresh],
  )

  const signedIn = (me: Me) => setAuth({ kind: 'in', me })

  switch (auth.kind) {
    case 'loading':
      return <div className="auth" aria-busy="true" />
    case 'error':
      return (
        <div className="auth">
          <div className="auth-card">
            <h1>Sem conexão</h1>
            <p className="auth-lead">{auth.message}</p>
            <button className="primary" onClick={boot}>
              Tentar de novo
            </button>
          </div>
        </div>
      )
    case 'setup':
      return <Setup onSignedIn={signedIn} onAlreadyDone={() => setAuth({ kind: 'login' })} />
    case 'login':
      return <Login notice={auth.notice} onSignedIn={signedIn} />
  }
  return (
    <SessionContext.Provider value={session}>
      <Workspace />
    </SessionContext.Provider>
  )
}

function Workspace() {
  const session = useSession()
  const [loc, setLoc] = useState(parseHash)
  const [collapsed, setCollapsed] = useState(readCollapsed)
  const [mobileNav, setMobileNav] = useState(false)
  const [uploadOpen, setUploadOpen] = useState(false)
  const stats = useLoad(api.stats, 'stats', 5000)
  const boxes = useLoad(api.mailboxes, 'mailboxes', 15000)

  useEffect(() => {
    const onHash = () => {
      setLoc(parseHash())
      setMobileNav(false)
    }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])

  function toggleCollapsed() {
    setCollapsed((c) => {
      try {
        localStorage.setItem('docflow:sidebar', c ? 'expanded' : 'collapsed')
      } catch {
        /* storage unavailable: keep in memory */
      }
      return !c
    })
  }

  const lastSync = boxes.data?.items
    .map((m) => m.last_sync_at)
    .filter(Boolean)
    .sort()
    .at(-1)
  const brokenBoxes = boxes.data?.items.filter((m) => m.enabled && m.last_error).length ?? 0

  return (
    <div className={`shell${collapsed ? ' collapsed' : ''}${mobileNav ? ' nav-open' : ''}`}>
      <Sidebar
        loc={loc}
        stats={stats.data}
        lastSync={lastSync}
        hasMailboxes={(boxes.data?.items.length ?? 0) > 0}
        brokenBoxes={brokenBoxes}
        isAdmin={session.isAdmin}
        onCollapse={toggleCollapsed}
        onUpload={() => {
          setMobileNav(false)
          setUploadOpen(true)
        }}
      />
      <button className="nav-scrim" aria-label="Fechar menu" onClick={() => setMobileNav(false)} tabIndex={-1} />
      <div className="main">
        <Topbar
          loc={loc}
          onMenu={() => setMobileNav(true)}
          uploadOpen={uploadOpen}
          setUploadOpen={setUploadOpen}
          onUploaded={stats.reload}
        />
        <main className="content">
          {loc.route === 'painel' && <Dashboard stats={stats.data} statsError={stats.error} />}
          {loc.route === 'documentos' && <Documents key={loc.params.toString()} params={loc.params} />}
          {loc.route === 'caixas' && <Mailboxes />}
          {loc.route === 'auditoria' && <Audit />}
          {loc.route === 'usuarios' && <Users />}
        </main>
      </div>
    </div>
  )
}

type NavItem = {
  label: string
  icon: IconName
  to: Route
  params?: Record<string, string>
  badge?: number
  tone?: 'err'
}

function Sidebar(props: {
  loc: Location
  stats?: Stats
  lastSync?: string
  hasMailboxes: boolean
  brokenBoxes: number
  isAdmin: boolean
  onCollapse: () => void
  onUpload: () => void
}) {
  const s = props.stats?.by_status ?? {}
  const queued = (s.pending ?? 0) + (s.processing ?? 0)
  const sections: { title: string; items: NavItem[] }[] = [
    { title: 'Visão geral', items: [{ label: 'Painel', icon: 'grid', to: 'painel' }] },
    {
      title: 'Documentos',
      items: [
        { label: 'Todos os documentos', icon: 'files', to: 'documentos' },
        { label: 'Na fila', icon: 'queue', to: 'documentos', params: { status: 'pending' }, badge: queued },
        {
          label: 'Com falha',
          icon: 'alert',
          to: 'documentos',
          params: { status: 'failed' },
          badge: s.failed,
          tone: 'err',
        },
      ],
    },
    {
      title: 'Entrada',
      items: [{ label: 'Caixas de e-mail', icon: 'inbox', to: 'caixas', badge: props.brokenBoxes, tone: 'err' }],
    },
    { title: 'Registro', items: [{ label: 'Auditoria', icon: 'audit', to: 'auditoria' }] },
  ]
  if (props.isAdmin) {
    sections.push({ title: 'Administração', items: [{ label: 'Usuários', icon: 'users', to: 'usuarios' }] })
  }
  const isActive = (it: NavItem) =>
    props.loc.route === it.to && (props.loc.params.get('status') ?? '') === (it.params?.status ?? '')

  return (
    <aside className="sidebar" aria-label="Navegação principal">
      <div className="brand">
        <img src="/favicon.svg" alt="" width={36} height={36} />
        <div className="brand-text">
          <strong>DocFlow</strong>
          <span>Automação de documentos</span>
        </div>
        <button className="square collapse-btn" onClick={props.onCollapse} aria-label="Recolher ou expandir menu">
          <Icon name="chevronLeft" size={18} />
        </button>
      </div>

      <Greeting lastSync={props.lastSync} hasMailboxes={props.hasMailboxes} />

      <nav>
        {sections.map((sec) => (
          <div key={sec.title} className="nav-section">
            <h3>{sec.title}</h3>
            {sec.items.map((it) => {
              const active = isActive(it)
              return (
                <a
                  key={it.label}
                  href={href(it.to, it.params)}
                  className={active ? 'active' : undefined}
                  aria-current={active ? 'page' : undefined}
                  title={it.label}
                >
                  <Icon name={it.icon} size={20} />
                  <span className="label">{it.label}</span>
                  {!!it.badge && <span className={`badge${it.tone ? ` ${it.tone}` : ''}`}>{it.badge}</span>}
                  {active && <span className="active-bar" aria-hidden />}
                </a>
              )
            })}
          </div>
        ))}
        <div className="nav-section">
          <h3>Ações</h3>
          <button className="nav-action" onClick={props.onUpload} title="Enviar arquivos">
            <Icon name="upload" size={20} />
            <span className="label">Enviar arquivos</span>
          </button>
          <a href={api.exportUrl({})} title="Exportar Excel">
            <Icon name="download" size={20} />
            <span className="label">Exportar Excel</span>
          </a>
        </div>
      </nav>
      <AccountMenu />
    </aside>
  )
}

function Greeting(props: { lastSync?: string; hasMailboxes: boolean }) {
  const { user, prev_login_at } = useSession()
  return (
    <div className="greeting">
      <h2>
        Olá,
        <br />
        {firstName(user.name) || user.email}
      </h2>
      <p>{prev_login_at ? `Último acesso: ${relative(prev_login_at)}` : 'Este é o seu primeiro acesso'}</p>
      <p>
        {props.lastSync
          ? `Última sincronização: ${relative(props.lastSync)}`
          : props.hasMailboxes
            ? 'Aguardando a primeira sincronização'
            : 'Nenhuma caixa de e-mail conectada'}
      </p>
    </div>
  )
}

function AccountMenu() {
  const { user, signOut } = useSession()
  const [open, setOpen] = useState(false)
  const [changingPassword, setChangingPassword] = useState(false)
  const box = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    const onClick = (e: MouseEvent) => {
      if (box.current && !box.current.contains(e.target as Node)) setOpen(false)
    }
    window.addEventListener('keydown', onKey)
    window.addEventListener('mousedown', onClick)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('mousedown', onClick)
    }
  }, [open])

  return (
    <div className="account" ref={box}>
      {open && (
        <div className="account-menu" role="menu">
          <button
            role="menuitem"
            onClick={() => {
              setOpen(false)
              setChangingPassword(true)
            }}
          >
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

function Topbar(props: {
  loc: Location
  onMenu: () => void
  uploadOpen: boolean
  setUploadOpen: (v: boolean) => void
  onUploaded: () => void
}) {
  const [q, setQ] = useState('')
  const pop = useRef<HTMLDivElement>(null)
  const { uploadOpen, setUploadOpen } = props

  useEffect(() => {
    if (!uploadOpen) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setUploadOpen(false)
    const onClick = (e: MouseEvent) => {
      if (pop.current && !pop.current.contains(e.target as Node)) setUploadOpen(false)
    }
    window.addEventListener('keydown', onKey)
    window.addEventListener('mousedown', onClick)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('mousedown', onClick)
    }
  }, [uploadOpen, setUploadOpen])

  const status = props.loc.params.get('status')
  const current =
    props.loc.route === 'documentos' && status === 'pending'
      ? 'Na fila'
      : props.loc.route === 'documentos' && status === 'failed'
        ? 'Com falha'
        : ROUTE_LABELS[props.loc.route]

  return (
    <header className="topbar">
      <button className="square menu-btn" onClick={props.onMenu} aria-label="Abrir menu">
        <Icon name="menu" size={18} />
      </button>
      <nav className="breadcrumb" aria-label="Você está em">
        <Icon name="home" size={22} />
        <a href={href('painel')}>Visão geral</a>
        <span aria-hidden>/</span>
        <span aria-current="page">{current}</span>
      </nav>
      <form
        className="search"
        role="search"
        onSubmit={(e) => {
          e.preventDefault()
          navigate('documentos', q.trim() ? { q: q.trim() } : undefined)
        }}
      >
        <Icon name="search" size={18} />
        <input
          type="search"
          placeholder="Buscar documentos…"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          aria-label="Buscar documentos"
        />
      </form>
      <div className="upload-pop" ref={pop}>
        <button className="ghost" onClick={() => setUploadOpen(!uploadOpen)} aria-expanded={uploadOpen}>
          <Icon name="upload" size={18} />
          <span className="hide-sm">Enviar arquivos</span>
        </button>
        {uploadOpen && (
          <div className="popover" role="dialog" aria-label="Enviar arquivos">
            <Upload onDone={props.onUploaded} />
          </div>
        )}
      </div>
    </header>
  )
}
