import { useState } from 'react'
import { api, type Mailbox } from '../api'
import { dateTime, errorMessage } from '../format'
import { useLoad } from '../hooks'
import { Icon } from '../icons'
import { useSession } from '../session'

const PROVIDERS = {
  gmail: { label: 'Gmail / Google Workspace', host: 'imap.gmail.com' },
  outlook: { label: 'Outlook / Microsoft 365', host: 'outlook.office365.com' },
  imap: { label: 'Outro servidor IMAP', host: '' },
} as const

type Provider = keyof typeof PROVIDERS
type AuthType = Mailbox['auth_type']
type SyncResult = Awaited<ReturnType<typeof api.syncMailbox>>

function syncSummary(name: string, s: SyncResult) {
  return `${name}: ${s.messages} mensagem(ns), ${s.new} documento(s) novo(s), ${s.duplicates} duplicado(s).`
}

export default function Mailboxes() {
  const { isAdmin } = useSession()
  const { data, error, reload } = useLoad(api.mailboxes, 'mailboxes', 10000)
  const [adding, setAdding] = useState(false)
  const [msg, setMsg] = useState<{ ok: boolean; text: string }>()
  const [busy, setBusy] = useState<string>()

  /** Runs an action on one mailbox, then reloads the list. `describe` turns its result into a success message. */
  async function act<T>(id: string, action: () => Promise<T>, describe?: (result: T) => string) {
    setBusy(id)
    setMsg(undefined)
    try {
      const result = await action()
      if (describe) setMsg({ ok: true, text: describe(result) })
      await reload()
    } catch (e) {
      setMsg({ ok: false, text: errorMessage(e) })
    } finally {
      setBusy(undefined)
    }
  }

  return (
    <>
      <header className="page-head">
        <div>
          <p className="kicker-row">
            <Icon name="inbox" size={16} /> Entrada
          </p>
          <h1>Caixas de e-mail</h1>
          <p>
            Os anexos das caixas ativas são buscados automaticamente a cada poucos minutos.
            {!isAdmin && ' Só administradores adicionam, pausam ou removem caixas.'}
          </p>
        </div>
        {isAdmin && (
          <div className="actions">
            <button className="primary" onClick={() => setAdding((v) => !v)}>
              {adding ? (
                'Cancelar'
              ) : (
                <>
                  <Icon name="plus" size={18} /> Adicionar caixa
                </>
              )}
            </button>
          </div>
        )}
      </header>

      {adding && (
        <NewMailbox
          onCreated={() => {
            setAdding(false)
            reload()
          }}
        />
      )}
      {error && <div className="alert">{error}</div>}
      {msg && <div className={msg.ok ? 'notice' : 'alert'}>{msg.text}</div>}

      <div className="mailboxes">
        {data?.items.length === 0 && !adding && (
          <div className="card empty">
            {isAdmin
              ? 'Nenhuma caixa configurada. Adicione uma conta Gmail, Outlook ou IMAP para começar a receber documentos por e-mail.'
              : 'Nenhuma caixa configurada ainda. Peça a um administrador para conectar uma conta de e-mail.'}
          </div>
        )}
        {data?.items.map((m) => (
          <article key={m.id} className={`card mailbox${m.enabled ? '' : ' disabled'}`}>
            <div className="mailbox-main">
              <div className="min0">
                <h2 className="truncate">{m.name}</h2>
                <p className="muted truncate">
                  {PROVIDERS[m.provider].label} · {m.username} · pasta {m.folder} ·{' '}
                  {m.auth_type === 'oauth2' ? 'OAuth2' : 'senha de app'}
                </p>
              </div>
              <MailboxState m={m} />
            </div>
            {m.last_error && <div className="alert small">{m.last_error}</div>}
            <div className="mailbox-actions">
              <button
                disabled={busy === m.id || !m.enabled}
                onClick={() => act(m.id, () => api.syncMailbox(m.id), (r) => syncSummary(m.name, r))}
              >
                <Icon name="refresh" size={16} />
                {busy === m.id ? 'Sincronizando…' : 'Sincronizar agora'}
              </button>
              {isAdmin && (
                <>
                  <button
                    disabled={busy === m.id}
                    onClick={() => act(m.id, () => api.setMailboxEnabled(m.id, !m.enabled))}
                  >
                    <Icon name={m.enabled ? 'pause' : 'play'} size={16} />
                    {m.enabled ? 'Pausar' : 'Ativar'}
                  </button>
                  <button
                    className="danger"
                    disabled={busy === m.id}
                    onClick={() =>
                      confirm(`Remover a caixa “${m.name}”? Os documentos já recebidos são mantidos.`) &&
                      act(m.id, () => api.deleteMailbox(m.id))
                    }
                  >
                    <Icon name="trash" size={16} />
                    Remover
                  </button>
                </>
              )}
            </div>
          </article>
        ))}
      </div>
    </>
  )
}

function MailboxState({ m }: { m: Mailbox }) {
  if (!m.enabled) return <span className="status s-pending">Pausada</span>
  if (m.last_error) return <span className="status s-failed">Com erro</span>
  if (!m.last_sync_at) return <span className="status s-pending">Aguardando 1ª leitura</span>
  return (
    <span className="status s-processed" title={`Última leitura: ${dateTime(m.last_sync_at)}`}>
      Ativa · {dateTime(m.last_sync_at)}
    </span>
  )
}

function NewMailbox({ onCreated }: { onCreated: () => void }) {
  const [provider, setProvider] = useState<Provider>('gmail')
  const [auth, setAuth] = useState<AuthType>('password')
  const [err, setErr] = useState<string>()
  const [saving, setSaving] = useState(false)

  async function submit(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>
    setSaving(true)
    setErr(undefined)
    try {
      await api.createMailbox({
        ...form,
        provider,
        auth_type: auth,
        port: form.port ? Number(form.port) : undefined,
      })
      onCreated()
    } catch (e) {
      setErr(errorMessage(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <form className="card form" onSubmit={submit}>
      <h2>Nova caixa de e-mail</h2>
      <div className="form-grid">
        <label>
          Provedor
          <select value={provider} onChange={(e) => setProvider(e.target.value as Provider)}>
            {Object.entries(PROVIDERS).map(([k, v]) => (
              <option key={k} value={k}>
                {v.label}
              </option>
            ))}
          </select>
        </label>
        <label>
          Nome de exibição
          <input name="name" placeholder="Ex.: Fiscal – Cliente ACME" />
        </label>
        <label>
          E-mail / usuário
          <input name="username" type="email" required placeholder="fiscal@empresa.com.br" />
        </label>
        <label>
          Pasta
          <input name="folder" placeholder="INBOX" />
        </label>
        {provider === 'imap' && (
          <>
            <label>
              Servidor IMAP
              <input name="host" required placeholder="imap.empresa.com.br" />
            </label>
            <label>
              Porta (TLS)
              <input name="port" type="number" placeholder="993" />
            </label>
          </>
        )}
        <label>
          Autenticação
          <select value={auth} onChange={(e) => setAuth(e.target.value as AuthType)}>
            <option value="password">Senha de app</option>
            <option value="oauth2">OAuth2 (refresh token)</option>
          </select>
        </label>
        {auth === 'password' ? (
          <label>
            Senha de app
            <input name="password" type="password" required autoComplete="new-password" />
          </label>
        ) : (
          <>
            <label>
              Client ID
              <input name="client_id" required />
            </label>
            <label>
              Client secret
              <input name="client_secret" type="password" autoComplete="new-password" />
            </label>
            <label className="wide">
              Refresh token
              <input name="refresh_token" type="password" required autoComplete="new-password" />
            </label>
            {provider === 'imap' && (
              <label className="wide">
                Token URL
                <input name="token_url" type="url" required />
              </label>
            )}
          </>
        )}
      </div>
      <p className="hint">
        {provider === 'gmail' &&
          auth === 'password' &&
          'Gmail: ative a verificação em duas etapas e gere uma “senha de app” em myaccount.google.com/apppasswords.'}
        {provider === 'outlook' &&
          'Microsoft 365 desativou senha comum no IMAP: use OAuth2 com um app registrado no Entra ID (escopo IMAP.AccessAsUser.All).'}{' '}
        As credenciais são criptografadas (AES-256-GCM) antes de ir para o banco.
      </p>
      {err && <div className="alert">{err}</div>}
      <div className="actions">
        <button className="primary" disabled={saving}>
          {saving ? 'Salvando…' : 'Salvar caixa'}
        </button>
      </div>
    </form>
  )
}
