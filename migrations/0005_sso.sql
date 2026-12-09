-- Connexion par le fournisseur d'identité d'une organisation (OIDC). Port de
-- internal/identity/migrations/00010_sso.sql, avec le secret chiffré dès le départ.

-- Une personne arrivée par SSO n'a pas de mot de passe.
ALTER TABLE users ALTER COLUMN password_hash DROP NOT NULL;

-- Une connexion par organisation.
CREATE TABLE sso_connections (
    tenant_id            uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    issuer               text NOT NULL,
    client_id            text NOT NULL,
    client_secret_sealed bytea NOT NULL,
    -- Le rôle donné à la première connexion.
    default_role         text NOT NULL DEFAULT 'member' CHECK (default_role IN ('member', 'admin')),
    -- Seuls ces domaines d'email entrent (vide : tous ceux que le fournisseur accepte).
    allowed_domains      text[] NOT NULL DEFAULT '{}',
    -- Obligatoire : un mot de passe n'ouvre plus l'organisation, sauf celui d'un owner.
    enforced             boolean NOT NULL DEFAULT false,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);

-- Qui est une personne chez le fournisseur. Le subject ne change jamais, l'email si.
CREATE TABLE sso_identities (
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    issuer     text NOT NULL,
    subject    text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, issuer, subject)
);

ALTER TABLE sso_connections ENABLE ROW LEVEL SECURITY;
ALTER TABLE sso_connections FORCE ROW LEVEL SECURITY;
ALTER TABLE sso_identities ENABLE ROW LEVEL SECURITY;
ALTER TABLE sso_identities FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sso_connections
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
CREATE POLICY tenant_isolation ON sso_identities
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Ce qu'on retient pendant que le navigateur est chez le fournisseur : dix minutes, une fois.
CREATE TABLE sso_states (
    state_hash      bytea PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    nonce           text NOT NULL,
    verifier        text NOT NULL,
    expires_at      timestamptz NOT NULL
);

-- Comment la session a été ouverte : une session par mot de passe n'entre pas
-- dans une organisation qui exige le SSO.
ALTER TABLE sessions ADD COLUMN via text NOT NULL DEFAULT 'password' CHECK (via IN ('password', 'sso'));

GRANT SELECT, INSERT, UPDATE, DELETE ON sso_connections, sso_identities, sso_states TO pulse_app;
