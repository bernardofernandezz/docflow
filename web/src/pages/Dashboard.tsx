import { useMemo, useState } from 'react'
import { api, type Document, type Stats } from '../api'
import AreaChart from '../components/AreaChart'
import TypeAvatar from '../components/TypeAvatar'
import { STATUS_LABELS, docName, money, moneyCompact, percent, relative, shortDate, typeLabel } from '../format'
import { useLoad } from '../hooks'
import { Icon, type IconName } from '../icons'
import { href } from '../nav'
import DocumentDetail from './DocumentDetail'

const TYPE_CODES: Record<string, string> = {
  nota_fiscal: 'NF',
  boleto: 'BOL',
  contrato: 'CTR',
  recibo: 'REC',
  extrato_bancario: 'EXT',
  holerite: 'HOL',
  comprovante_pagamento: 'CMP',
  guia_imposto: 'GUIA',
  outros: 'DOC',
}

const sum = (values: number[]) => values.reduce((a, b) => a + b, 0)

type Trend = { kind: 'flat' } | { kind: 'new' } | { kind: 'pct'; value: number }

/** The last 7 days against the 7 before. "new" means there was nothing to compare with. */
function trend(values: number[]): Trend {
  const lastWeek = sum(values.slice(-7))
  const weekBefore = sum(values.slice(-14, -7))
  if (weekBefore === 0) return lastWeek === 0 ? { kind: 'flat' } : { kind: 'new' }
  const value = (lastWeek - weekBefore) / weekBefore
  return Math.abs(value) < 0.005 ? { kind: 'flat' } : { kind: 'pct', value }
}

/** Colours a trend: "up" is good news, "down" is bad news. For failures, growth is bad news. */
function trendTone(t: Trend, growthIsBad: boolean): 'up' | 'down' | 'flat' {
  if (t.kind === 'flat') return 'flat'
  const grew = t.kind === 'new' || t.value > 0
  return grew === growthIsBad ? 'down' : 'up'
}

function trendText(t: Trend) {
  if (t.kind === 'pct') return `${t.value > 0 ? '+' : '−'} ${percent(Math.abs(t.value))}`
  if (t.kind === 'new') return 'novo nesta semana'
  return 'sem variação'
}

type MetricCard = {
  key: string
  title: string
  icon: IconName
  accent: string
  metricLabel: string
  values: number[]
  format: (v: number) => string
  link: string
  growthIsBad: boolean
}

export default function Dashboard({ stats, statsError }: { stats?: Stats; statsError?: string }) {
  const daily = stats?.daily ?? []
  const labels = daily.map((d) => shortDate(d.day))
  const types = Object.entries(stats?.by_type ?? {}).sort((a, b) => b[1] - a[1])

  const cards: MetricCard[] = [
    {
      key: 'received',
      title: 'Recebidos',
      icon: 'inbox',
      accent: 'indigo',
      metricLabel: 'Documentos',
      values: daily.map((d) => d.count),
      format: (v: number) => String(v),
      link: href('documentos'),
      growthIsBad: false,
    },
    {
      key: 'value',
      title: 'Valor identificado',
      icon: 'recibo',
      accent: 'amber',
      metricLabel: 'Soma dos valores totais',
      values: daily.map((d) => d.value),
      format: moneyCompact,
      link: href('documentos', { status: 'processed' }),
      growthIsBad: false,
    },
    {
      key: 'failed',
      title: 'Falhas',
      icon: 'alert',
      accent: 'red',
      metricLabel: 'Documentos com erro',
      values: daily.map((d) => d.failed),
      format: (v: number) => String(v),
      link: href('documentos', { status: 'failed' }),
      growthIsBad: true,
    },
  ]

  return (
    <>
      {types.length > 0 && (
        <div className="strip" aria-label="Documentos processados por tipo">
          {types.map(([t, n]) => (
            <a key={t} href={href('documentos', { type: t })} className="strip-item">
              <TypeAvatar type={t} size={22} />
              <strong>{typeLabel(t)}</strong>
              <span className="num">{n}</span>
              {(stats?.value_by_type?.[t] ?? 0) > 0 && (
                <span className="num strong">{money(stats!.value_by_type[t])}</span>
              )}
            </a>
          ))}
        </div>
      )}

      <section className="hero">
        <p className="live-chip">
          <span className="live-dot" aria-hidden />
          Última atualização: <strong>{stats?.last_activity ? relative(stats.last_activity) : 'nenhuma ainda'}</strong>
        </p>
        <h1 className="display">
          Documentos
          <br />
          <span className="fade">em tempo real</span>
        </h1>
      </section>

      {statsError && <div className="alert">Não foi possível carregar o painel: {statsError}</div>}

      <section className="metric-cards">
        {cards.map((c) => {
          const t = trend(c.values)
          const fell = t.kind === 'pct' && t.value < 0
          return (
            <article key={c.key} className={`metric-card accent-${c.accent}`}>
              <header>
                <span className="metric-icon">
                  <Icon name={c.icon} size={22} />
                </span>
                <div className="min0">
                  <span className="kicker">Últimos 14 dias</span>
                  <h2>{c.title}</h2>
                </div>
                <a className="square" href={c.link} aria-label={`Ver documentos: ${c.title}`}>
                  <Icon name="arrowUpRight" size={18} />
                </a>
              </header>
              <div className="metric-body">
                <span className="metric-label">{c.metricLabel}</span>
                <strong className="metric-value num">{c.format(sum(c.values))}</strong>
                <div className={`trend ${trendTone(t, c.growthIsBad)}`}>
                  <span className="trend-icon">
                    <Icon name={fell ? 'trendDown' : 'trendUp'} size={15} />
                  </span>
                  <span className="trend-pill num">{trendText(t)}</span>
                  <span className="trend-note">vs. 7 dias anteriores</span>
                </div>
              </div>
              <AreaChart
                values={c.values}
                labels={labels}
                tone={c.key === 'failed' ? 'danger' : 'neutral'}
                formatPeak={c.format}
              />
            </article>
          )
        })}
      </section>

      <RecentDocuments />
    </>
  )
}

const FILTERS = [
  { key: 'all', label: 'Todos', query: {} },
  { key: 'nf', label: 'Notas fiscais', query: { type: 'nota_fiscal' } },
  { key: 'boleto', label: 'Boletos', query: { type: 'boleto' } },
  { key: 'failed', label: 'Falhas', query: { status: 'failed' } },
] as const

type SortKey = 'received' | 'name' | 'value'
type Sort = { key: SortKey; dir: 1 | -1 }

function sortValue(d: Document, key: SortKey) {
  if (key === 'name') return docName(d).toLowerCase()
  if (key === 'value') return d.fields.valor_total ?? -1
  return d.received_at
}

function compareBy(sort: Sort) {
  return (a: Document, b: Document) => {
    const va = sortValue(a, sort.key)
    const vb = sortValue(b, sort.key)
    if (va === vb) return 0
    return (va < vb ? -1 : 1) * sort.dir
  }
}

/** Clicking the current column flips it; a new column starts A→Z for names, largest/newest first otherwise. */
function nextSort(current: Sort, key: SortKey): Sort {
  if (current.key === key) return { key, dir: current.dir === 1 ? -1 : 1 }
  return { key, dir: key === 'name' ? 1 : -1 }
}

function confidenceTone(confidence: number) {
  if (confidence >= 0.7) return 'up'
  if (confidence >= 0.5) return 'mid'
  return 'down'
}

function RecentDocuments() {
  const [filter, setFilter] = useState<(typeof FILTERS)[number]['key']>('all')
  const [sort, setSort] = useState<Sort>({ key: 'received', dir: -1 })
  const [selected, setSelected] = useState<string>()
  const f = FILTERS.find((x) => x.key === filter)!
  const { data, error, loading, reload } = useLoad(() => api.documents({ ...f.query, limit: 8 }), filter, 4000)

  const rows = useMemo(() => [...(data?.items ?? [])].sort(compareBy(sort)), [data, sort])

  const sortBtn = (key: SortKey, label: string) => (
    <button
      className="th-sort"
      onClick={() => setSort((s) => nextSort(s, key))}
      aria-label={`Ordenar por ${label}`}
    >
      {label}
      <Icon name="sort" size={14} />
    </button>
  )
  const ariaSort = (key: SortKey) =>
    sort.key === key ? (sort.dir === 1 ? 'ascending' : 'descending') : undefined

  return (
    <section className="recent">
      <div className="section-head">
        <div>
          <p className="kicker-row">
            <Icon name="clock" size={16} /> Ao vivo
          </p>
          <h2>Documentos recentes</h2>
        </div>
        <div className="segmented" role="tablist" aria-label="Filtrar documentos recentes">
          {FILTERS.map((x) => (
            <button
              key={x.key}
              role="tab"
              aria-selected={filter === x.key}
              className={filter === x.key ? 'active' : undefined}
              onClick={() => setFilter(x.key)}
            >
              {x.label}
            </button>
          ))}
        </div>
      </div>

      {error && <div className="alert">{error}</div>}

      <div className="table-card">
        <table>
          <thead>
            <tr>
              <th className="col-no">Nº</th>
              <th aria-sort={ariaSort('name')}>{sortBtn('name', 'Documento')}</th>
              <th className="hide-md">Emissor</th>
              <th aria-sort={ariaSort('value')}>{sortBtn('value', 'Valor')}</th>
              <th className="hide-sm">Confiança</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((d, i) => (
              <tr
                key={d.id}
                tabIndex={0}
                onClick={() => setSelected(d.id)}
                onKeyDown={(e) => e.key === 'Enter' && setSelected(d.id)}
              >
                <td className="col-no muted num">#{i + 1}</td>
                <td>
                  <div className="doc-cell">
                    <TypeAvatar type={d.doc_type} />
                    <span className="truncate" title={docName(d)}>
                      {d.doc_type ? typeLabel(d.doc_type) : d.original_name}
                    </span>
                    <span className="code">{TYPE_CODES[d.doc_type] ?? '—'}</span>
                  </div>
                  <small className="truncate sub">{docName(d)}</small>
                </td>
                <td className="hide-md truncate-cell">{d.fields.emissor ?? <span className="muted">—</span>}</td>
                <td className="num nowrap">
                  {d.fields.valor_total !== undefined ? money(d.fields.valor_total) : <span className="muted">—</span>}
                </td>
                <td className="hide-sm">
                  {d.status === 'processed' ? (
                    <span className={`pct-pill ${confidenceTone(d.confidence)}`}>
                      {percent(d.confidence)}
                    </span>
                  ) : (
                    <span className="muted">—</span>
                  )}
                </td>
                <td>
                  <span className={`status s-${d.status}`}>{STATUS_LABELS[d.status]}</span>
                </td>
              </tr>
            ))}
            {!loading && rows.length === 0 && (
              <tr>
                <td colSpan={6} className="empty">
                  {filter === 'all'
                    ? 'Nenhum documento ainda. Conecte uma caixa de e-mail ou envie arquivos pelo botão “Enviar arquivos”.'
                    : 'Nenhum documento recente neste filtro.'}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <a className="see-all" href={href('documentos', f.query as Record<string, string>)}>
        Ver todos os documentos <Icon name="chevronRight" size={16} />
      </a>

      {selected && <DocumentDetail id={selected} onClose={() => setSelected(undefined)} onChange={reload} />}
    </section>
  )
}
