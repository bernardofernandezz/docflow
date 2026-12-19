import { useMemo, useState } from 'react'
import { api, type Document, type Stats } from '../api'
import AreaChart from '../components/AreaChart'
import { STATUS_LABELS, money, moneyCompact, percent, relative, shortDate, typeLabel, useLoad } from '../format'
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

export function TypeAvatar({ type, size = 28 }: { type: string; size?: number }) {
  return (
    <span className={`type-avatar ta-${type || 'outros'}`} style={{ width: size, height: size }} aria-hidden>
      <Icon name={(type || 'outros') as IconName} size={Math.round(size * 0.58)} />
    </span>
  )
}

/** Change of the last 7 days against the 7 before; null when there is no baseline. */
function trend(values: number[]) {
  const last = values.slice(-7).reduce((a, b) => a + b, 0)
  const prev = values.slice(-14, -7).reduce((a, b) => a + b, 0)
  if (prev === 0) return last === 0 ? { kind: 'flat' as const } : { kind: 'new' as const }
  const value = (last - prev) / prev
  return Math.abs(value) < 0.005 ? { kind: 'flat' as const } : { kind: 'pct' as const, value }
}

export default function Dashboard({ stats, statsError }: { stats?: Stats; statsError?: string }) {
  const daily = stats?.daily ?? []
  const labels = daily.map((d) => shortDate(d.day))
  const types = Object.entries(stats?.by_type ?? {}).sort((a, b) => b[1] - a[1])

  const cards = [
    {
      key: 'received',
      kicker: 'Últimos 14 dias',
      title: 'Recebidos',
      icon: 'inbox' as IconName,
      accent: 'indigo',
      metricLabel: 'Documentos',
      values: daily.map((d) => d.count),
      format: (v: number) => String(v),
      link: href('documentos'),
      badIsUp: false,
    },
    {
      key: 'value',
      kicker: 'Últimos 14 dias',
      title: 'Valor identificado',
      icon: 'recibo' as IconName,
      accent: 'amber',
      metricLabel: 'Soma dos valores totais',
      values: daily.map((d) => d.value),
      format: moneyCompact,
      link: href('documentos', { status: 'processed' }),
      badIsUp: false,
    },
    {
      key: 'failed',
      kicker: 'Últimos 14 dias',
      title: 'Falhas',
      icon: 'alert' as IconName,
      accent: 'red',
      metricLabel: 'Documentos com erro',
      values: daily.map((d) => d.failed),
      format: (v: number) => String(v),
      link: href('documentos', { status: 'failed' }),
      badIsUp: true,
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
          const total = c.values.reduce((a, b) => a + b, 0)
          const t = trend(c.values)
          const up = t.kind === 'pct' && t.value > 0
          const down = t.kind === 'pct' && t.value < 0
          const bad = (up && c.badIsUp) || (down && !c.badIsUp)
          const good = (up && !c.badIsUp) || (down && c.badIsUp) || (t.kind === 'new' && !c.badIsUp)
          const tone = bad || (t.kind === 'new' && c.badIsUp) ? 'down' : good ? 'up' : 'flat'
          return (
            <article key={c.key} className={`metric-card accent-${c.accent}`}>
              <header>
                <span className="metric-icon">
                  <Icon name={c.icon} size={22} />
                </span>
                <div className="min0">
                  <span className="kicker">{c.kicker}</span>
                  <h2>{c.title}</h2>
                </div>
                <a className="square" href={c.link} aria-label={`Ver documentos: ${c.title}`}>
                  <Icon name="arrowUpRight" size={18} />
                </a>
              </header>
              <div className="metric-body">
                <span className="metric-label">{c.metricLabel}</span>
                <strong className="metric-value num">{c.format(total)}</strong>
                <div className={`trend ${tone}`}>
                  <span className="trend-icon">
                    <Icon name={down ? 'trendDown' : 'trendUp'} size={15} />
                  </span>
                  <span className="trend-pill num">
                    {t.kind === 'pct'
                      ? `${t.value > 0 ? '+' : '−'} ${percent(Math.abs(t.value))}`
                      : t.kind === 'new'
                        ? 'novo nesta semana'
                        : 'sem variação'}
                  </span>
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

function RecentDocuments() {
  const [filter, setFilter] = useState<(typeof FILTERS)[number]['key']>('all')
  const [sort, setSort] = useState<{ key: SortKey; dir: 1 | -1 }>({ key: 'received', dir: -1 })
  const [selected, setSelected] = useState<string>()
  const f = FILTERS.find((x) => x.key === filter)!
  const { data, error, loading, reload } = useLoad(() => api.documents({ ...f.query, limit: 8 }), filter, 4000)

  const rows = useMemo(() => {
    const items = [...(data?.items ?? [])]
    const val = (d: Document) =>
      sort.key === 'name'
        ? (d.stored_name || d.original_name).toLowerCase()
        : sort.key === 'value'
          ? (d.fields.valor_total ?? -1)
          : d.received_at
    return items.sort((a, b) => (val(a) < val(b) ? -1 : val(a) > val(b) ? 1 : 0) * sort.dir)
  }, [data, sort])

  const sortBtn = (key: SortKey, label: string) => (
    <button
      className="th-sort"
      onClick={() => setSort((s) => ({ key, dir: s.key === key ? ((-s.dir) as 1 | -1) : key === 'name' ? 1 : -1 }))}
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
                    <span className="truncate" title={d.stored_name || d.original_name}>
                      {d.doc_type ? typeLabel(d.doc_type) : d.original_name}
                    </span>
                    <span className="code">{TYPE_CODES[d.doc_type] ?? '—'}</span>
                  </div>
                  <small className="truncate sub">{d.stored_name || d.original_name}</small>
                </td>
                <td className="hide-md truncate-cell">{d.fields.emissor ?? <span className="muted">—</span>}</td>
                <td className="num nowrap">{d.fields.valor_total !== undefined ? money(d.fields.valor_total) : <span className="muted">—</span>}</td>
                <td className="hide-sm">
                  {d.status === 'processed' ? (
                    <span className={`pct-pill ${d.confidence >= 0.7 ? 'up' : d.confidence >= 0.5 ? 'mid' : 'down'}`}>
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
