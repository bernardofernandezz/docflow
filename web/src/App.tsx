import { useEffect, useRef, useState } from 'react'
import { api, type Stats } from './api'
import Upload from './components/Upload'
import { relative, useLoad } from './format'
import { Icon, type IconName } from './icons'
import { ROUTE_LABELS, href, navigate, parseHash, type Location, type Route } from './nav'
import Audit from './pages/Audit'
import Dashboard from './pages/Dashboard'
import Documents from './pages/Documents'
import Mailboxes from './pages/Mailboxes'

function readCollapsed() {
  try {
    return localStorage.getItem('docflow:sidebar') === 'collapsed'
  } catch {
    return false
  }
}

export default function App() {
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
        { label: 'Com falha', icon: 'alert', to: 'documentos', params: { status: 'failed' }, badge: s.failed, tone: 'err' },
      ],
    },
    {
      title: 'Entrada',
      items: [{ label: 'Caixas de e-mail', icon: 'inbox', to: 'caixas', badge: props.brokenBoxes, tone: 'err' }],
    },
    { title: 'Registro', items: [{ label: 'Auditoria', icon: 'audit', to: 'auditoria' }] },
  ]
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

      <div className="greeting">
        <h2>
          Bem-vindo
          <br />
          de volta
        </h2>
        <p>
          {props.lastSync
            ? `Última sincronização: ${relative(props.lastSync)}`
            : props.hasMailboxes
              ? 'Aguardando a primeira sincronização'
              : 'Nenhuma caixa de e-mail conectada'}
        </p>
      </div>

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
    </aside>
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
