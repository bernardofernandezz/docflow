/** Mirrors auth.MinPasswordLen on the server. */
export const MIN_PASSWORD_LENGTH = 10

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

export type Role = 'admin' | 'member'

export interface User {
  id: string
  email: string
  name: string
  role: Role
  active: boolean
  created_at: string
  last_login_at?: string
}

export interface Me {
  user: User
  prev_login_at?: string
}

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

let onUnauthorized: (() => void) | undefined

/** Called when any request (other than the login itself) finds the session gone. */
export function setUnauthorizedHandler(fn: (() => void) | undefined) {
  onUnauthorized = fn
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, { credentials: 'same-origin', ...init })
  if (res.status === 401 && !path.startsWith('/api/auth/login')) onUnauthorized?.()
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
  setupNeeded: () => request<{ needed: boolean }>('/api/auth/setup'),
  setup: (body: { name: string; email: string; password: string }) =>
    request<Me>('/api/auth/setup', json(body)),
  login: (email: string, password: string) => request<Me>('/api/auth/login', json({ email, password })),
  logout: () => request<void>('/api/auth/logout', { method: 'POST' }),
  me: () => request<Me>('/api/auth/me'),
  changePassword: (current: string, next: string) =>
    request<void>('/api/auth/password', json({ current, new: next })),

  users: () => request<{ items: User[] }>('/api/users'),
  createUser: (body: { name: string; email: string; role: Role; password: string }) =>
    request<User>('/api/users', json(body)),
  updateUser: (id: string, body: Partial<Pick<User, 'name' | 'role' | 'active'>> & { password?: string }) =>
    request<User>(`/api/users/${id}`, json(body, 'PATCH')),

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
