import { useCallback, useEffect, useRef, useState } from 'react'
import type { Status } from './api'

export const TYPE_LABELS: Record<string, string> = {
  nota_fiscal: 'Nota fiscal',
  boleto: 'Boleto',
  contrato: 'Contrato',
  recibo: 'Recibo',
  extrato_bancario: 'Extrato bancário',
  holerite: 'Holerite',
  comprovante_pagamento: 'Comprovante',
  guia_imposto: 'Guia de imposto',
  outros: 'Outros',
}

export const STATUS_LABELS: Record<Status, string> = {
  pending: 'Na fila',
  processing: 'Processando',
  processed: 'Processado',
  failed: 'Falhou',
}

export const EVENT_LABELS: Record<string, string> = {
  received: 'Recebido',
  duplicate_skipped: 'Duplicata ignorada',
  processing_started: 'Processamento iniciado',
  extracted: 'Texto extraído',
  classified: 'Classificado',
  renamed: 'Renomeado',
  processed: 'Concluído',
  failed: 'Falhou',
  retry_scheduled: 'Nova tentativa agendada',
  reprocess_requested: 'Reprocessamento solicitado',
  downloaded: 'Arquivo baixado',
  exported: 'Exportação para Excel',
  mailbox_synced: 'Caixa sincronizada',
  mailbox_error: 'Erro na caixa de e-mail',
  mailbox_created: 'Caixa adicionada',
  mailbox_deleted: 'Caixa removida',
  mailbox_updated: 'Caixa ativada ou pausada',
  setup_completed: 'DocFlow configurado',
  login: 'Entrada no sistema',
  login_failed: 'Tentativa de entrada falhou',
  logout: 'Saída do sistema',
  password_changed: 'Senha alterada',
  password_reset: 'Senha redefinida',
  user_created: 'Usuário criado',
  user_updated: 'Usuário alterado',
}

export const ROLE_LABELS: Record<string, string> = { admin: 'Administrador', member: 'Membro' }
export const roleLabel = (r: string) => ROLE_LABELS[r] ?? r

/** "Ana Souza" -> "AS"; falls back to the e-mail's first letter. */
export function initials(name: string, email = '') {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  if (!parts.length) return (email[0] ?? '?').toUpperCase()
  const first = parts[0][0]
  const last = parts.length > 1 ? parts[parts.length - 1][0] : ''
  return (first + last).toUpperCase()
}

export const firstName = (name: string) => name.trim().split(/\s+/)[0] ?? ''

export const typeLabel = (t: string) => TYPE_LABELS[t] ?? (t || '—')

const brl = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL' })
export const money = (v: unknown) => (typeof v === 'number' ? brl.format(v) : '—')

const dt = new Intl.DateTimeFormat('pt-BR', { dateStyle: 'short', timeStyle: 'short' })
export const dateTime = (iso?: string) => (iso ? dt.format(new Date(iso)) : '—')

/** ISO date (YYYY-MM-DD) to dd/mm/aaaa without timezone shifts. */
export const isoDate = (s?: unknown) => {
  if (typeof s !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(s)) return '—'
  const [y, m, d] = s.split('-')
  return `${d}/${m}/${y}`
}

export const bytes = (n: number) => {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

const brlCompact = new Intl.NumberFormat('pt-BR', { style: 'currency', currency: 'BRL', notation: 'compact', maximumFractionDigits: 1 })
export const moneyCompact = (v: number) => (Math.abs(v) >= 100_000 ? brlCompact.format(v) : brl.format(v))

const rtf = new Intl.RelativeTimeFormat('pt-BR', { numeric: 'auto' })
/** "agora", "há 2 min", "há 3 h", then a date. */
export function relative(iso?: string, now = Date.now()) {
  if (!iso) return '—'
  const s = Math.round((new Date(iso).getTime() - now) / 1000)
  if (s > -45) return 'agora'
  if (s > -3600) return rtf.format(Math.round(s / 60), 'minute')
  if (s > -86400) return rtf.format(Math.round(s / 3600), 'hour')
  return dateTime(iso)
}

export const shortDate = (day: string) => {
  const [, m, d] = day.split('-')
  return `${d}/${m}`
}

export const percent = (v: number) => `${Math.round(v * 100)}%`

/** Fetch with loading/error state. Re-runs when `key` changes; `pollMs` refreshes on an interval. */
export function useLoad<T>(fn: () => Promise<T>, key: string, pollMs?: number | false) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<string>()
  const [loading, setLoading] = useState(true)
  const fnRef = useRef(fn)
  useEffect(() => {
    fnRef.current = fn
  })

  const reload = useCallback(async () => {
    try {
      const d = await fnRef.current()
      setData(d)
      setError(undefined)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    reload()
  }, [key, reload])

  useEffect(() => {
    if (!pollMs) return
    const t = setInterval(reload, pollMs)
    return () => clearInterval(t)
  }, [pollMs, reload])

  return { data, error, loading, reload }
}
