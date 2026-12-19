import { useCallback, useEffect, useMemo, useState } from 'react'
import { ApiError, api, setUnauthorizedHandler, type Mailbox, type Me } from './api'
import Sidebar from './components/Sidebar'
import Topbar from './components/Topbar'
import { useLoad } from './hooks'
import { parseHash } from './nav'
import Audit from './pages/Audit'
import Dashboard from './pages/Dashboard'
import Documents from './pages/Documents'
import Mailboxes from './pages/Mailboxes'
import { Login, Setup } from './pages/SignIn'
import Users from './pages/Users'
import { SessionContext, type Session } from './session'

const SIDEBAR_KEY = 'docflow:sidebar'

function readCollapsed() {
  try {
    return localStorage.getItem(SIDEBAR_KEY) === 'collapsed'
  } catch {
    return false
  }
}

function saveCollapsed(collapsed: boolean) {
  try {
    localStorage.setItem(SIDEBAR_KEY, collapsed ? 'collapsed' : 'expanded')
  } catch {
    // Storage can be blocked (private windows); the choice then lasts until reload.
  }
}

/** The most recent sync across all mailboxes, and how many active ones are failing. */
function mailboxHealth(boxes: Mailbox[] = []) {
  const lastSync = boxes
    .map((m) => m.last_sync_at)
    .filter(Boolean)
    .sort()
    .at(-1)
  const broken = boxes.filter((m) => m.enabled && m.last_error).length
  return { lastSync, broken }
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

  // A 401 on any request means the session ended elsewhere (expired, revoked, password reset).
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
      saveCollapsed(!c)
      return !c
    })
  }

  function openUpload() {
    setMobileNav(false)
    setUploadOpen(true)
  }

  const { lastSync, broken } = mailboxHealth(boxes.data?.items)

  return (
    <div className={`shell${collapsed ? ' collapsed' : ''}${mobileNav ? ' nav-open' : ''}`}>
      <Sidebar
        loc={loc}
        stats={stats.data}
        lastSync={lastSync}
        hasMailboxes={(boxes.data?.items.length ?? 0) > 0}
        brokenBoxes={broken}
        onCollapse={toggleCollapsed}
        onUpload={openUpload}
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
