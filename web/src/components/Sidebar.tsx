import { api, type Stats } from '../api'
import { firstName, relative } from '../format'
import { Icon, type IconName } from '../icons'
import { href, type Location, type Route } from '../nav'
import { useSession } from '../session'
import AccountMenu from './AccountMenu'

type NavItem = {
  label: string
  icon: IconName
  to: Route
  params?: Record<string, string>
  badge?: number
  tone?: 'err'
}

type NavSection = { title: string; items: NavItem[] }

function navSections(stats: Stats | undefined, brokenBoxes: number, isAdmin: boolean): NavSection[] {
  const byStatus = stats?.by_status ?? {}
  const queued = (byStatus.pending ?? 0) + (byStatus.processing ?? 0)
  const sections: NavSection[] = [
    { title: 'Visão geral', items: [{ label: 'Painel', icon: 'grid', to: 'painel' }] },
    {
      title: 'Documentos',
      items: [
        { label: 'Todos os documentos', icon: 'files', to: 'documentos' },
        { label: 'Na fila', icon: 'queue', to: 'documentos', params: { status: 'pending' }, badge: queued },
        { label: 'Com falha', icon: 'alert', to: 'documentos', params: { status: 'failed' }, badge: byStatus.failed, tone: 'err' },
      ],
    },
    {
      title: 'Entrada',
      items: [{ label: 'Caixas de e-mail', icon: 'inbox', to: 'caixas', badge: brokenBoxes, tone: 'err' }],
    },
    { title: 'Registro', items: [{ label: 'Auditoria', icon: 'audit', to: 'auditoria' }] },
  ]
  if (isAdmin) {
    sections.push({ title: 'Administração', items: [{ label: 'Usuários', icon: 'users', to: 'usuarios' }] })
  }
  return sections
}

function isActive(item: NavItem, loc: Location) {
  return loc.route === item.to && (loc.params.get('status') ?? '') === (item.params?.status ?? '')
}

export default function Sidebar(props: {
  loc: Location
  stats?: Stats
  lastSync?: string
  hasMailboxes: boolean
  brokenBoxes: number
  onCollapse: () => void
  onUpload: () => void
}) {
  const { isAdmin } = useSession()
  const sections = navSections(props.stats, props.brokenBoxes, isAdmin)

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
        {sections.map((section) => (
          <div key={section.title} className="nav-section">
            <h3>{section.title}</h3>
            {section.items.map((item) => (
              <NavLink key={item.label} item={item} active={isActive(item, props.loc)} />
            ))}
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

function NavLink({ item, active }: { item: NavItem; active: boolean }) {
  return (
    <a
      href={href(item.to, item.params)}
      className={active ? 'active' : undefined}
      aria-current={active ? 'page' : undefined}
      title={item.label}
    >
      <Icon name={item.icon} size={20} />
      <span className="label">{item.label}</span>
      {!!item.badge && <span className={`badge${item.tone ? ` ${item.tone}` : ''}`}>{item.badge}</span>}
      {active && <span className="active-bar" aria-hidden />}
    </a>
  )
}

function syncStatus(lastSync: string | undefined, hasMailboxes: boolean) {
  if (lastSync) return `Última sincronização: ${relative(lastSync)}`
  if (hasMailboxes) return 'Aguardando a primeira sincronização'
  return 'Nenhuma caixa de e-mail conectada'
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
      <p>{syncStatus(props.lastSync, props.hasMailboxes)}</p>
    </div>
  )
}
