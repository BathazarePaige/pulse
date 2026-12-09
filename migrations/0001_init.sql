-- Pulse, réécrit en Next.js : le schéma du cœur produit en un seul fichier.
-- Il reprend les tables des services identity et monitor du projet Go, avec les
-- mêmes règles d'isolation par organisation (Row-Level Security).
--
-- L'application se connecte avec le rôle pulse_app, qui n'est pas propriétaire
-- des tables : les politiques s'appliquent donc toujours à elle.

-- ─── Identité ──────────────────────────────────────────────────────────────

CREATE TABLE organizations (
    id         uuid PRIMARY KEY,
    name       text NOT NULL,
    slug       text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Une personne, pas une ligne d'un tenant : pas de tenant_id, pas de politique.
CREATE TABLE users (
    id            uuid PRIMARY KEY,
    email         text NOT NULL,
    password_hash text NOT NULL,
    verified_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

CREATE TABLE members (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    email      text NOT NULL,
    role       text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email)
);
CREATE INDEX members_user_id_idx ON members (user_id);
ALTER TABLE members ENABLE ROW LEVEL SECURITY;
ALTER TABLE members FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON members
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
-- Une personne lit ses propres adhésions, et rien d'autre : c'est ce qui permet
-- de choisir une organisation à la connexion.
CREATE POLICY own_memberships ON members FOR SELECT
    USING (user_id = nullif(current_setting('app.user_id', true), '')::uuid);

CREATE TABLE sessions (
    token_hash      bytea PRIMARY KEY,
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

CREATE TABLE email_tokens (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text NOT NULL CHECK (purpose IN ('verify', 'reset')),
    expires_at timestamptz NOT NULL
);

CREATE TABLE invitations (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email      text NOT NULL,
    role       text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    token_hash bytea NOT NULL,
    invited_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, email)
);
ALTER TABLE invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE invitations FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invitations
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Remplace les compteurs Redis du throttle de connexion.
CREATE TABLE login_attempts (
    key        text PRIMARY KEY,
    count      integer NOT NULL,
    expires_at timestamptz NOT NULL
);

-- ─── Clés API ──────────────────────────────────────────────────────────────

CREATE TABLE api_keys (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name         text NOT NULL,
    prefix       text NOT NULL UNIQUE,
    secret_hash  bytea NOT NULL,
    scopes       text[] NOT NULL,
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz,
    last_used_at timestamptz,
    revoked_at   timestamptz
);
ALTER TABLE api_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE api_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON api_keys
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Le préfixe d'une clé dit à quelle organisation elle appartient, avant qu'on
-- sache qui appelle. Rien d'autre n'est lisible sans tenant.
CREATE TABLE api_key_prefixes (
    prefix    text PRIMARY KEY,
    tenant_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE
);

-- ─── Moniteurs ─────────────────────────────────────────────────────────────

CREATE TABLE monitors (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name             text NOT NULL,
    url              text NOT NULL,
    interval_seconds integer NOT NULL,
    timeout_seconds  integer NOT NULL,
    expected_status  integer NOT NULL DEFAULT 0,
    paused           boolean NOT NULL DEFAULT false,
    status           text NOT NULL DEFAULT 'unknown' CHECK (status IN ('unknown', 'up', 'down')),
    checked_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id)
);
ALTER TABLE monitors ENABLE ROW LEVEL SECURITY;
ALTER TABLE monitors FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON monitors
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

CREATE TABLE check_results (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL,
    monitor_id     uuid NOT NULL,
    started_at     timestamptz NOT NULL,
    method         text NOT NULL DEFAULT 'GET',
    up             boolean NOT NULL,
    skipped        boolean NOT NULL DEFAULT false,
    status_code    integer NOT NULL DEFAULT 0,
    error          text NOT NULL DEFAULT '',
    remote_address text NOT NULL DEFAULT '',
    dns_us         integer NOT NULL DEFAULT 0,
    connect_us     integer NOT NULL DEFAULT 0,
    tls_us         integer NOT NULL DEFAULT 0,
    first_byte_us  integer NOT NULL DEFAULT 0,
    total_us       integer NOT NULL DEFAULT 0,
    FOREIGN KEY (tenant_id, monitor_id) REFERENCES monitors (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX check_results_latest_idx ON check_results (tenant_id, monitor_id, id DESC);
ALTER TABLE check_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE check_results FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON check_results
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Le planning des vérifications. Il ne contient que des identifiants et des
-- heures, et c'est la seule table que le worker lit sans tenant : il réclame
-- un tour, puis travaille comme l'organisation du moniteur.
CREATE TABLE schedule (
    monitor_id    uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL,
    due_at        timestamptz NOT NULL,
    claimed_until timestamptz,
    FOREIGN KEY (tenant_id, monitor_id) REFERENCES monitors (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX schedule_due_idx ON schedule (due_at);

-- Une clé d'idempotence par requête de création, gardée un jour.
CREATE TABLE idempotency_keys (
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    key        text NOT NULL,
    request    text NOT NULL,
    status     integer,
    response   jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, key)
);
ALTER TABLE idempotency_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE idempotency_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON idempotency_keys
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- ─── Droits du rôle applicatif ─────────────────────────────────────────────

GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO pulse_app;
