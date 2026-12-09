-- Les agrégats des vérifications, heure par heure et par moniteur : ils gardent
-- l'historique (disponibilité, temps de réponse, p50/p95) après la purge des
-- vérifications brutes. Écrits dans la transaction du résultat.

CREATE TABLE check_stats_hourly (
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    monitor_id uuid NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    hour       timestamptz NOT NULL,
    checks     integer NOT NULL DEFAULT 0,
    up         integer NOT NULL DEFAULT 0,
    total_us   bigint NOT NULL DEFAULT 0, -- somme des temps des vérifications réussies
    -- Histogramme des temps des vérifications réussies, bornes dans src/lib/analytics/latency.ts :
    -- il s'additionne d'heure en heure, d'où les p50/p95 sur n'importe quelle période.
    latency    integer[] NOT NULL,
    PRIMARY KEY (monitor_id, hour)
);
CREATE INDEX check_stats_hourly_tenant_idx ON check_stats_hourly (tenant_id, hour);
ALTER TABLE check_stats_hourly ENABLE ROW LEVEL SECURITY;
ALTER TABLE check_stats_hourly FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON check_stats_hourly
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON check_stats_hourly TO pulse_app;

-- Les bornes (ms) de l'histogramme, la dernière case prend le reste. À garder égales à BOUNDS_MS.
CREATE FUNCTION latency_bin(total_us bigint) RETURNS integer LANGUAGE sql IMMUTABLE AS $$
  SELECT width_bucket(total_us / 1000.0,
    ARRAY[25, 50, 75, 100, 150, 200, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000, 30000]::numeric[]) + 1
$$;

-- L'historique déjà là. Les politiques s'appliquent aussi au propriétaire : on passe
-- organisation par organisation.
DO $$
DECLARE o uuid;
BEGIN
  FOR o IN SELECT id FROM organizations LOOP
    PERFORM set_config('app.tenant_id', o::text, true);
    INSERT INTO check_stats_hourly (tenant_id, monitor_id, hour, checks, up, total_us, latency)
    WITH g AS (
      SELECT c.tenant_id, c.monitor_id, date_trunc('hour', c.started_at) AS h, count(*)::int AS checks,
             count(*) FILTER (WHERE c.up)::int AS up, coalesce(sum(c.total_us) FILTER (WHERE c.up), 0) AS total_us
      FROM check_results c JOIN monitors m ON m.id = c.monitor_id
      WHERE NOT c.skipped GROUP BY 1, 2, 3
    ), hist AS (
      SELECT monitor_id, date_trunc('hour', started_at) AS h, latency_bin(total_us) AS b, count(*)::int AS n
      FROM check_results WHERE up AND NOT skipped GROUP BY 1, 2, 3
    )
    SELECT g.tenant_id, g.monitor_id, g.h, g.checks, g.up, g.total_us,
           ARRAY(SELECT coalesce((SELECT n FROM hist WHERE hist.monitor_id = g.monitor_id AND hist.h = g.h AND hist.b = s), 0)
                 FROM generate_series(1, 18) s ORDER BY s)
    FROM g;
  END LOOP;
  PERFORM set_config('app.tenant_id', '', true);
END $$;

-- Pour les chiffres internes (MRR) : un abonnement Stripe se paie au mois ou à l'année.
ALTER TABLE billing_accounts ADD COLUMN billing_interval text NOT NULL DEFAULT 'month'
    CHECK (billing_interval IN ('month', 'year'));
