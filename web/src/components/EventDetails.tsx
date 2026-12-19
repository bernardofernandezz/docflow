import { percent, roleLabel } from '../format'

const DETAIL_LABELS: Record<string, string> = {
  label: 'tipo',
  confidence: 'confiança',
  pages: 'páginas',
  ocr: 'OCR',
  from: 'de',
  to: 'para',
  error: 'erro',
  duration_ms: 'duração (ms)',
  stored_name: 'nome',
  name: 'arquivo',
  subject: 'assunto',
  attempt: 'tentativa',
  email: 'e-mail',
  ip: 'IP',
  mailbox: 'caixa',
  username: 'conta',
  provider: 'provedor',
  rows: 'linhas',
  filters: 'filtros',
}

const HIDDEN_DETAILS = new Set(['scores', 'doc_type', 'mime', 'size', 'source', 'chars', 'delay_seconds', 'attempts'])

function isEmpty(v: unknown) {
  return v === '' || v === null || v === undefined
}

function formatDetail(key: string, value: unknown): string {
  if (typeof value === 'boolean') return value ? 'sim' : 'não'
  if (key === 'confidence' && typeof value === 'number') return percent(value)
  if (key === 'perfil') return roleLabel(String(value))
  return String(value)
}

/** The key facts of an audit event, as "label: value" pairs. */
export default function EventDetails({ details }: { details: Record<string, unknown> }) {
  const entries = Object.entries(details).filter(([k, v]) => !HIDDEN_DETAILS.has(k) && !isEmpty(v))
  if (!entries.length) return null
  return (
    <div className="ev-details">
      {entries.map(([k, v]) => (
        <span key={k}>
          {DETAIL_LABELS[k] ?? k}: <b>{formatDetail(k, v)}</b>
        </span>
      ))}
    </div>
  )
}
