import { useEffect, useState } from 'react'
import { api, type DocumentQuery } from '../api'
import { Icon } from '../icons'
import { STATUS_LABELS, TYPE_LABELS, dateTime, money, typeLabel, useLoad } from '../format'
import { TypeAvatar } from './Dashboard'
import DocumentDetail from './DocumentDetail'

const PAGE = 50

export default function Documents({ params }: { params: URLSearchParams }) {
  const [filter, setFilter] = useState<DocumentQuery>(() => ({
    q: params.get('q') ?? '',
    status: params.get('status') ?? '',
    type: params.get('type') ?? '',
    from: '',
    to: '',
  }))
  const [search, setSearch] = useState(filter.q ?? '')
  const [offset, setOffset] = useState(0)
  const [selected, setSelected] = useState<string>()

  // Debounce the free-text search.
  useEffect(() => {
    const t = setTimeout(() => {
      setFilter((f) => ({ ...f, q: search }))
      setOffset(0)
    }, 300)
    return () => clearTimeout(t)
  }, [search])

  const { data, error, loading, reload } = useLoad(
    () => api.documents({ ...filter, limit: PAGE, offset }),
    JSON.stringify({ ...filter, offset }),
    3000,
  )

  const set = (k: keyof DocumentQuery) => (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => {
    setFilter((f) => ({ ...f, [k]: e.target.value }))
    setOffset(0)
  }
  const total = data?.total ?? 0

  return (
    <>
      <header className="page-head">
        <div>
          <p className="kicker-row">
            <Icon name="files" size={16} /> Arquivo
          </p>
          <h1>Documentos</h1>
          <p>{loading && !data ? 'Carregando…' : `${total} documento${total === 1 ? '' : 's'}`}</p>
        </div>
        <div className="actions">
          <a className="button primary" href={api.exportUrl(filter)}>
            <Icon name="download" size={18} /> Exportar Excel
          </a>
        </div>
      </header>

      <div className="filters">
        <input
          className="grow"
          type="search"
          placeholder="Buscar por nome, emissor, CNPJ, remetente…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          aria-label="Buscar"
        />
        <select value={filter.status} onChange={set('status')} aria-label="Status">
          <option value="">Todos os status</option>
          {Object.entries(STATUS_LABELS).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
        <select value={filter.type} onChange={set('type')} aria-label="Tipo">
          <option value="">Todos os tipos</option>
          {Object.entries(TYPE_LABELS).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
        <label className="date">
          De <input type="date" value={filter.from} onChange={set('from')} />
        </label>
        <label className="date">
          Até <input type="date" value={filter.to} onChange={set('to')} />
        </label>
      </div>

      {error && <div className="alert">Não foi possível carregar: {error}</div>}

      <div className="table-card">
        <table>
          <thead>
            <tr>
              <th>Recebido</th>
              <th>Arquivo</th>
              <th className="hide-md">Emissor</th>
              <th className="right">Valor</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map((d) => (
              <tr
                key={d.id}
                onClick={() => setSelected(d.id)}
                className={selected === d.id ? 'selected' : undefined}
                tabIndex={0}
                onKeyDown={(e) => e.key === 'Enter' && setSelected(d.id)}
              >
                <td className="nowrap muted">{dateTime(d.received_at)}</td>
                <td className="file-cell">
                  <div className="doc-cell">
                    <TypeAvatar type={d.doc_type} />
                    <span className="truncate" title={d.stored_name || d.original_name}>
                    {d.stored_name || d.original_name}
                    </span>
                  </div>
                  <small className="truncate sub">
                    {d.doc_type ? `${typeLabel(d.doc_type)} · ` : ''}
                    {d.source === 'email' ? d.email_from : 'Upload manual'}
                  </small>
                </td>
                <td className="truncate-cell hide-md">{d.fields.emissor ?? '—'}</td>
                <td className="right nowrap num">{money(d.fields.valor_total)}</td>
                <td>
                  <span className={`status s-${d.status}`}>{STATUS_LABELS[d.status]}</span>
                </td>
              </tr>
            ))}
            {data && data.items.length === 0 && (
              <tr>
                <td colSpan={5} className="empty">
                  Nenhum documento encontrado com esses filtros.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {total > PAGE && (
        <div className="pager">
          <button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>
            Anterior
          </button>
          <span>
            {offset + 1}–{Math.min(offset + PAGE, total)} de {total}
          </span>
          <button disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            Próxima
          </button>
        </div>
      )}

      {selected && (
        <DocumentDetail id={selected} onClose={() => setSelected(undefined)} onChange={reload} />
      )}
    </>
  )
}
