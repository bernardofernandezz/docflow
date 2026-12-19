import { useState } from 'react'
import { api } from '../api'
import { Icon } from '../icons'
import { navigate } from '../nav'
import { EVENT_LABELS, dateTime, useLoad } from '../format'
import { EventDetails } from './DocumentDetail'

const PAGE = 100

export default function Audit() {
  const [event, setEvent] = useState('')
  const [offset, setOffset] = useState(0)
  const { data, error } = useLoad(() => api.audit({ event, limit: PAGE, offset }), `${event}:${offset}`, 5000)
  const total = data?.total ?? 0

  return (
    <>
      <header className="page-head">
        <div>
          <p className="kicker-row">
            <Icon name="audit" size={16} /> Registro
          </p>
          <h1>Auditoria</h1>
          <p>Registro imutável de tudo que aconteceu com cada documento e caixa de e-mail.</p>
        </div>
      </header>
      <div className="filters">
        <select
          value={event}
          onChange={(e) => {
            setEvent(e.target.value)
            setOffset(0)
          }}
          aria-label="Evento"
        >
          <option value="">Todos os eventos</option>
          {Object.entries(EVENT_LABELS).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
      </div>
      {error && <div className="alert">{error}</div>}
      <div className="table-card">
        <table>
          <thead>
            <tr>
              <th>Quando</th>
              <th>Evento</th>
              <th>Documento</th>
              <th>Detalhes</th>
              <th>Origem</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map((e) => (
              <tr key={e.id} className={`ev-row ev-${e.event}`}>
                <td className="nowrap muted">{dateTime(e.created_at)}</td>
                <td className="nowrap">
                  <span className="ev-dot" />
                  {EVENT_LABELS[e.event] ?? e.event}
                </td>
                <td className="truncate-cell">
                  {e.document_id ? (
                    <button className="link" onClick={() => navigate('documentos', { q: e.document_name ?? '' })}>
                      {e.document_name}
                    </button>
                  ) : (
                    '—'
                  )}
                </td>
                <td>
                  <EventDetails details={e.details} />
                </td>
                <td className="nowrap muted">{e.actor}</td>
              </tr>
            ))}
            {data && data.items.length === 0 && (
              <tr>
                <td colSpan={5} className="empty">
                  Nenhum evento registrado.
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
    </>
  )
}
