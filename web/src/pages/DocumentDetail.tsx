import { useState } from 'react'
import { api, type Document } from '../api'
import EventDetails from '../components/EventDetails'
import { EVENT_LABELS, STATUS_LABELS, bytes, dateTime, docName, errorMessage, isoDate, money, percent, typeLabel } from '../format'
import { useEscape, useLoad } from '../hooks'
import { Icon } from '../icons'

const TABS = { dados: 'Dados extraídos', arquivo: 'Visualizar', texto: 'Texto' } as const
type Tab = keyof typeof TABS

export default function DocumentDetail(props: { id: string; onClose: () => void; onChange: () => void }) {
  const { data, error, reload } = useLoad(() => api.document(props.id), props.id, 2500)
  const [busy, setBusy] = useState(false)
  const [tab, setTab] = useState<Tab>('dados')
  useEscape(props.onClose)

  const d = data?.document
  const f = d?.fields ?? {}

  async function reprocess() {
    setBusy(true)
    try {
      await api.reprocess(props.id)
      await reload()
      props.onChange()
    } catch (e) {
      alert(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="drawer-backdrop" onClick={props.onClose}>
      <aside className="drawer" onClick={(e) => e.stopPropagation()} aria-label="Detalhes do documento">
        <header className="drawer-head">
          <div className="min0">
            <h2 className="truncate" title={d && docName(d)}>
              {d ? docName(d) : 'Carregando…'}
            </h2>
            {d && (
              <p className="muted">
                <span className={`status s-${d.status}`}>{STATUS_LABELS[d.status]}</span> {summary(d)}
              </p>
            )}
          </div>
          <button className="square" onClick={props.onClose} aria-label="Fechar">
            <Icon name="close" size={18} />
          </button>
        </header>

        {error && <div className="alert">{error}</div>}
        {d?.error && (
          <div className="alert">
            <strong>Erro:</strong> {d.error}
          </div>
        )}

        {d && (
          <>
            <div className="drawer-actions">
              <a className="button primary" href={api.fileUrl(d.id)}>
                <Icon name="download" size={18} /> Baixar
              </a>
              <button onClick={reprocess} disabled={busy || d.status === 'processing'}>
                <Icon name="refresh" size={18} />
                {busy ? 'Enviando…' : 'Reprocessar'}
              </button>
            </div>

            <div className="tabs" role="tablist">
              {(Object.keys(TABS) as Tab[]).map((t) => (
                <button
                  key={t}
                  role="tab"
                  aria-selected={tab === t}
                  className={tab === t ? 'active' : undefined}
                  onClick={() => setTab(t)}
                >
                  {TABS[t]}
                </button>
              ))}
            </div>

            {tab === 'dados' && (
              <>
                <dl className="fields">
                  <Field label="Emissor" value={f.emissor} />
                  <Field label="CNPJ do emissor" value={f.cnpj_emissor} mono />
                  <Field label="Número" value={f.numero && (f.serie ? `${f.numero} (série ${f.serie})` : f.numero)} />
                  <Field label="Data de emissão" value={f.data_emissao && isoDate(f.data_emissao)} />
                  <Field label="Vencimento" value={f.vencimento && isoDate(f.vencimento)} />
                  <Field label="Valor total" value={f.valor_total !== undefined ? money(f.valor_total) : undefined} />
                  <Field label="Chave de acesso" value={f.chave_acesso} mono wide />
                  <Field label="Linha digitável" value={f.linha_digitavel} mono wide />
                  <Field label="Outros CNPJs" value={f.cnpjs?.slice(1).join(', ')} mono wide />
                  <Field label="CPFs" value={f.cpfs?.join(', ')} mono wide />
                </dl>
                <h3>Origem</h3>
                <dl className="fields">
                  <Field label="Recebido em" value={dateTime(d.received_at)} />
                  <Field label="Canal" value={d.source === 'email' ? 'E-mail' : 'Upload manual'} />
                  <Field label="Remetente" value={d.email_from} wide />
                  <Field label="Assunto" value={d.email_subject} wide />
                  <Field label="Nome original" value={d.original_name} wide />
                  <Field label="Local de armazenamento" value={d.storage_key} mono wide />
                </dl>
              </>
            )}

            {tab === 'arquivo' && (
              <div className="preview">
                <FilePreview doc={d} />
              </div>
            )}

            {tab === 'texto' && (
              <pre className="excerpt">{d.text_excerpt || 'Nenhum texto extraído ainda.'}</pre>
            )}

            <h3>Histórico</h3>
            <ol className="timeline">
              {data?.events.map((e) => (
                <li key={e.id} className={`ev-${e.event}`}>
                  <div>
                    <strong>{EVENT_LABELS[e.event] ?? e.event}</strong>
                    <span className="muted"> · {e.actor}</span>
                  </div>
                  <EventDetails details={e.details} />
                  <time className="muted">{dateTime(e.created_at)}</time>
                </li>
              ))}
            </ol>
          </>
        )}
      </aside>
    </div>
  )
}

function Field(props: { label: string; value?: string | number | false; mono?: boolean; wide?: boolean }) {
  if (props.value === undefined || props.value === '' || props.value === false) return null
  return (
    <div className={props.wide ? 'wide' : undefined}>
      <dt>{props.label}</dt>
      <dd className={props.mono ? 'mono' : undefined}>{props.value}</dd>
    </div>
  )
}

/** "Boleto · confiança 92% · 2 pág. · 180 KB · OCR" */
function summary(d: Document) {
  const parts = []
  if (d.doc_type) parts.push(typeLabel(d.doc_type), `confiança ${percent(d.confidence)}`)
  if (d.page_count > 0) parts.push(`${d.page_count} pág.`)
  parts.push(bytes(d.size_bytes))
  if (d.ocr_used) parts.push('OCR')
  return parts.join(' · ')
}

function FilePreview({ doc }: { doc: Document }) {
  if (doc.mime_type === 'application/pdf') return <iframe src={api.fileUrl(doc.id, true)} title="Pré-visualização" />
  if (doc.mime_type === 'image/tiff') return <p className="muted">Pré-visualização indisponível para TIFF. Use “Baixar”.</p>
  return <img src={api.fileUrl(doc.id, true)} alt={doc.original_name} />
}
