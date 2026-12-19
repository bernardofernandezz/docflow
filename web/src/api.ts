export type Status = 'pending' | 'processing' | 'processed' | 'failed'

export interface DocFields {
  emissor?: string
  cnpj_emissor?: string
  cnpjs?: string[]
  cpfs?: string[]
  numero?: string
  serie?: string
  data_emissao?: string
  vencimento?: string
  valor_total?: number
  chave_acesso?: string
  linha_digitavel?: string
  banco?: string
  [key: string]: unknown
}

export interface Document {
  id: string
  source: 'email' | 'upload'
  mailbox_id?: string
  email_from?: string
  email_subject?: string
  received_at: string
  original_name: string
  stored_name: string
  storage_key: string
  mime_type: string
  size_bytes: number
  status: Status
  doc_type: string
  confidence: number
  fields: DocFields
  text_excerpt: string
  page_count: number
  ocr_used: boolean
  attempts: number
  error?: string
  processed_at?: string
}

export interface AuditEvent {
  id: number
  document_id?: string
  mailbox_id?: string
  event: string
  actor: string
  details: Record<string, unknown>
  created_at: string
  document_name?: string
}

export interface Mailbox {
  id: string
  name: string
  provider: 'gmail' | 'outlook' | 'imap'
  host: string
  port: number
  username: string
  auth_type: 'password' | 'oauth2'
  folder: string
  last_uid: number
  enabled: boolean
  last_sync_at?: string
  last_error?: string
  created_at: string
}

export interface Stats {
  total: number
  by_status: Partial<Record<Status, number>>
  by_type: Record<string, number>
  value_by_type: Record<string, number>
  daily: { day: string; count: number; failed: number; value: number }[]
  last_activity?: string
}

export interface DocumentQuery {
  q?: string
  status?: string
  type?: string
  from?: string
  to?: string
  limit?: number
  offset?: number
}

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init)
  if (!res.ok) {
    let msg = `Erro ${res.status}`
    try {
      const body = await res.json()
      if (body?.error) msg = body.error
    } catch {
      /* not JSON */
    }
    throw new ApiError(res.status, msg)
  }
  if (res.status === 204) return undefined as T
  return res.json()
}

export function qs(params: object): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') p.set(k, String(v))
  }
  const s = p.toString()
  return s ? `?${s}` : ''
}

const json = (body: unknown, method = 'POST'): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

export const api = {
  stats: () => request<Stats>('/api/stats'),
  documents: (q: DocumentQuery) =>
    request<{ items: Document[]; total: number }>(`/api/documents${qs(q)}`),
  document: (id: string) =>
    request<{ document: Document; events: AuditEvent[] }>(`/api/documents/${id}`),
  reprocess: (id: string) => request<void>(`/api/documents/${id}/reprocess`, { method: 'POST' }),
  upload: (files: File[]) => {
    const form = new FormData()
    files.forEach((f) => form.append('file', f))
    return request<{
      results: { name: string; document?: Document; duplicate?: boolean; error?: string }[]
    }>('/api/documents', { method: 'POST', body: form })
  },
  fileUrl: (id: string, inline = false) => `/api/documents/${id}/file${inline ? '?inline=1' : ''}`,
  exportUrl: (q: DocumentQuery) => `/api/export.xlsx${qs({ ...q, limit: undefined, offset: undefined })}`,

  audit: (q: { event?: string; document_id?: string; limit?: number; offset?: number }) =>
    request<{ items: AuditEvent[]; total: number }>(`/api/audit${qs(q)}`),

  mailboxes: () => request<{ items: Mailbox[] }>('/api/mailboxes'),
  createMailbox: (body: Record<string, unknown>) => request<Mailbox>('/api/mailboxes', json(body)),
  setMailboxEnabled: (id: string, enabled: boolean) =>
    request<Mailbox>(`/api/mailboxes/${id}`, json({ enabled }, 'PATCH')),
  deleteMailbox: (id: string) => request<void>(`/api/mailboxes/${id}`, { method: 'DELETE' }),
  syncMailbox: (id: string) =>
    request<{ messages: number; new: number; duplicates: number; skipped: number }>(
      `/api/mailboxes/${id}/sync`,
      { method: 'POST' },
    ),
}
