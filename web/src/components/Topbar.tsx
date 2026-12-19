import { useCallback, useRef, useState } from 'react'
import { useDismiss } from '../hooks'
import { Icon } from '../icons'
import { ROUTE_LABELS, href, navigate, type Location } from '../nav'
import Upload from './Upload'

const STATUS_PAGE_TITLES = new Map([
  ['pending', 'Na fila'],
  ['failed', 'Com falha'],
])

function pageTitle(loc: Location) {
  const status = loc.params.get('status') ?? ''
  const statusTitle = loc.route === 'documentos' ? STATUS_PAGE_TITLES.get(status) : undefined
  return statusTitle ?? ROUTE_LABELS[loc.route]
}

export default function Topbar(props: {
  loc: Location
  onMenu: () => void
  uploadOpen: boolean
  setUploadOpen: (open: boolean) => void
  onUploaded: () => void
}) {
  const { uploadOpen, setUploadOpen } = props
  const [query, setQuery] = useState('')
  const popover = useRef<HTMLDivElement>(null)
  const closeUpload = useCallback(() => setUploadOpen(false), [setUploadOpen])
  useDismiss(popover, uploadOpen, closeUpload)

  function search(e: React.FormEvent) {
    e.preventDefault()
    const q = query.trim()
    navigate('documentos', q ? { q } : undefined)
  }

  return (
    <header className="topbar">
      <button className="square menu-btn" onClick={props.onMenu} aria-label="Abrir menu">
        <Icon name="menu" size={18} />
      </button>
      <nav className="breadcrumb" aria-label="Você está em">
        <Icon name="home" size={22} />
        <a href={href('painel')}>Visão geral</a>
        <span aria-hidden>/</span>
        <span aria-current="page">{pageTitle(props.loc)}</span>
      </nav>
      <form className="search" role="search" onSubmit={search}>
        <Icon name="search" size={18} />
        <input
          type="search"
          placeholder="Buscar documentos…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          aria-label="Buscar documentos"
        />
      </form>
      <div className="upload-pop" ref={popover}>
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
