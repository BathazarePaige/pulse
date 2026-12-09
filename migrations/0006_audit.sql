-- Le journal d'audit de chaque organisation : une ligne par entrée, écrite dans la
-- même transaction que l'action, jamais modifiée ni effacée. Port de
-- internal/audit/migrations/00001_trail.sql.
--
-- Pas de clé étrangère vers organizations : supprimer une organisation ne doit pas
-- emporter sa trace (et le trigger plus bas l'interdirait de toute façon).
CREATE TABLE audit_entries (
    tenant_id   uuid NOT NULL,
    seq         bigint NOT NULL CHECK (seq > 0),
    id          uuid NOT NULL,
    occurred_at timestamptz NOT NULL,
    -- Des copies de champs du corps, pour les filtres. Ce qu'on montre, c'est le corps.
    action      text NOT NULL,
    actor_id    text NOT NULL,
    target_id   text NOT NULL,
    body        bytea NOT NULL, -- l'entrée, exactement les octets hashés
    prev_hash   bytea NOT NULL,
    hash        bytea NOT NULL,
    PRIMARY KEY (tenant_id, seq)
);
CREATE INDEX audit_entries_action_idx ON audit_entries (tenant_id, action, seq);
CREATE INDEX audit_entries_actor_idx ON audit_entries (tenant_id, actor_id, seq);

ALTER TABLE audit_entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_entries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON audit_entries
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Même un rôle qui en aurait le droit ne change pas une ligne écrite.
CREATE FUNCTION audit_entries_only_grow() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'les entrées du journal d''audit ne sont jamais modifiées ni supprimées'
        USING ERRCODE = 'insufficient_privilege';
END
$$;
CREATE TRIGGER audit_entries_only_grow BEFORE UPDATE OR DELETE ON audit_entries
    FOR EACH ROW EXECUTE FUNCTION audit_entries_only_grow();
CREATE TRIGGER audit_entries_never_emptied BEFORE TRUNCATE ON audit_entries
    FOR EACH STATEMENT EXECUTE FUNCTION audit_entries_only_grow();

-- La dernière entrée de chaque organisation. Chaque ajout verrouille sa ligne : les
-- entrées rejoignent la chaîne une à une. Seulement un numéro et un hash, sans RLS,
-- pour que le worker trouve toutes les chaînes à signer.
CREATE TABLE audit_heads (
    tenant_id uuid PRIMARY KEY,
    seq       bigint NOT NULL,
    hash      bytea NOT NULL
);

-- Notre signature sur la dernière entrée d'une chaîne, chaque jour, avec une clé que
-- la base n'a pas. Donnée au client avec chaque export.
CREATE TABLE audit_checkpoints (
    tenant_id uuid NOT NULL,
    seq       bigint NOT NULL,
    hash      bytea NOT NULL,
    signed_at timestamptz NOT NULL,
    key_id    text NOT NULL,
    signature bytea NOT NULL,
    PRIMARY KEY (tenant_id, seq)
);
ALTER TABLE audit_checkpoints ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_checkpoints FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON audit_checkpoints
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- L'application ajoute et lit. Rien d'autre.
GRANT SELECT, INSERT ON audit_entries, audit_checkpoints TO pulse_app;
GRANT SELECT, INSERT, UPDATE ON audit_heads TO pulse_app;
