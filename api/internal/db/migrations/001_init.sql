CREATE TABLE mailboxes (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    provider    text NOT NULL CHECK (provider IN ('gmail', 'outlook', 'imap')),
    host        text NOT NULL,
    port        int  NOT NULL DEFAULT 993,
    username    text NOT NULL,
    auth_type   text NOT NULL CHECK (auth_type IN ('password', 'oauth2')),
    credentials bytea NOT NULL,           -- AES-GCM encrypted JSON
    folder      text NOT NULL DEFAULT 'INBOX',
    last_uid    bigint NOT NULL DEFAULT 0,
    uid_validity bigint NOT NULL DEFAULT 0,
    enabled     boolean NOT NULL DEFAULT true,
    last_sync_at timestamptz,
    last_error  text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE documents (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source        text NOT NULL CHECK (source IN ('email', 'upload')),
    mailbox_id    uuid REFERENCES mailboxes(id) ON DELETE SET NULL,
    message_id    text NOT NULL DEFAULT '',
    email_from    text NOT NULL DEFAULT '',
    email_subject text NOT NULL DEFAULT '',
    received_at   timestamptz NOT NULL DEFAULT now(),
    original_name text NOT NULL,
    stored_name   text NOT NULL DEFAULT '',
    storage_key   text NOT NULL,
    sha256        text NOT NULL UNIQUE,
    mime_type     text NOT NULL,
    size_bytes    bigint NOT NULL,
    status        text NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'processing', 'processed', 'failed')),
    doc_type      text NOT NULL DEFAULT '',
    confidence    real NOT NULL DEFAULT 0,
    fields        jsonb NOT NULL DEFAULT '{}',
    text_excerpt  text NOT NULL DEFAULT '',
    page_count    int  NOT NULL DEFAULT 0,
    ocr_used      boolean NOT NULL DEFAULT false,
    attempts      int  NOT NULL DEFAULT 0,
    error         text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    processed_at  timestamptz
);

CREATE INDEX documents_status_idx   ON documents (status);
CREATE INDEX documents_type_idx     ON documents (doc_type);
CREATE INDEX documents_received_idx ON documents (received_at DESC);

CREATE TABLE audit_events (
    id          bigserial PRIMARY KEY,
    document_id uuid REFERENCES documents(id) ON DELETE CASCADE,
    mailbox_id  uuid REFERENCES mailboxes(id) ON DELETE SET NULL,
    event       text NOT NULL,
    actor       text NOT NULL DEFAULT 'system',
    details     jsonb NOT NULL DEFAULT '{}',
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX audit_events_document_idx ON audit_events (document_id, created_at);
CREATE INDEX audit_events_created_idx  ON audit_events (created_at DESC);
