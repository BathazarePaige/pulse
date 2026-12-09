-- Droits par plan, mesure d'usage, quotas et limites de débit.

-- Une exception posée à la main pour une organisation : une limite à elle.
CREATE TABLE entitlement_overrides (
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    key        text NOT NULL,
    value      bigint NOT NULL CHECK (value >= 0),
    reason     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, key)
);

-- Les vérifications de chaque organisation, heure par heure. Écrites dans la même
-- transaction que le résultat : chaque vérification compte une fois.
CREATE TABLE usage_hourly (
    tenant_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    hour      timestamptz NOT NULL,
    checks    bigint NOT NULL DEFAULT 0,
    failures  bigint NOT NULL DEFAULT 0,
    skipped   bigint NOT NULL DEFAULT 0, -- sautées : quota dépassé
    PRIMARY KEY (tenant_id, hour)
);

-- Les alertes de quota déjà données, une par seuil et par mois.
CREATE TABLE quota_alerts (
    tenant_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    period    text NOT NULL, -- AAAA-MM
    level     int NOT NULL,  -- 80, 100
    at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, period, level)
);

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['entitlement_overrides', 'usage_hourly', 'quota_alerts'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format($p$CREATE POLICY tenant_isolation ON %I
      USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
      WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)$p$, t);
  END LOOP;
END $$;

-- Les seaux de jetons de l'API : une clé, une organisation, une personne. Sans RLS :
-- rien qu'un nom, un nombre et une heure.
CREATE TABLE rate_buckets (
    key        text PRIMARY KEY,
    tokens     double precision NOT NULL,
    updated_at timestamptz NOT NULL
);

GRANT SELECT ON entitlement_overrides TO pulse_app;
GRANT SELECT, INSERT, UPDATE ON usage_hourly TO pulse_app;
GRANT SELECT, INSERT ON quota_alerts TO pulse_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON rate_buckets TO pulse_app;
