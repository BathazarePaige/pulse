-- Notifications, la suite : webhooks sortants (Standard Webhooks), emails de
-- facturation et de quota, rappels Mobile Money, rapport hebdomadaire.

-- Une URL d'une organisation, qui reçoit les événements qu'elle a choisis (tous si vide).
CREATE TABLE webhook_endpoints (
    id                   uuid PRIMARY KEY,
    tenant_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    url                  text NOT NULL,
    description          text NOT NULL DEFAULT '',
    events               text[] NOT NULL DEFAULT '{}',
    secret_sealed        bytea NOT NULL,
    -- Après une rotation, l'ancien secret signe encore 24 h : le temps de déployer le nouveau.
    previous_sealed      bytea,
    previous_until       timestamptz,
    enabled              boolean NOT NULL DEFAULT true,
    disabled_reason      text,
    consecutive_failures integer NOT NULL DEFAULT 0, -- livraisons en échec définitif de suite
    failing_since        timestamptz, -- le premier de ces échecs
    created_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_endpoints_tenant_idx ON webhook_endpoints (tenant_id);

-- Un événement pour un endpoint : son corps est figé, ses tentatives sont comptées.
CREATE TABLE webhook_deliveries (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL,
    endpoint_id  uuid NOT NULL REFERENCES webhook_endpoints ON DELETE CASCADE,
    event_id     text NOT NULL, -- webhook-id : le même à chaque tentative
    event_type   text NOT NULL,
    payload      jsonb NOT NULL,
    status       text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'failed')),
    attempts     integer NOT NULL DEFAULT 0,
    response_status integer,
    error        text,
    sent_at      timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_deliveries_endpoint_idx ON webhook_deliveries (endpoint_id, id DESC);

-- La file, comme sends : des IDs et des heures, sans politique, lue pour toutes les organisations.
CREATE TABLE webhook_sends (
    delivery_id uuid PRIMARY KEY REFERENCES webhook_deliveries ON DELETE CASCADE,
    tenant_id   uuid NOT NULL,
    due_at      timestamptz NOT NULL
);
CREATE INDEX webhook_sends_due_idx ON webhook_sends (due_at);

-- Ce qui a déjà été dit une fois : un rappel Mobile Money par échéance et par délai,
-- un rapport par semaine.
CREATE TABLE reminders_sent (
    tenant_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    key       text NOT NULL, -- « mm:2027-01-09:7 », « weekly:2026-W50 »
    at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, key)
);

DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['webhook_endpoints', 'webhook_deliveries', 'reminders_sent'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format($p$CREATE POLICY tenant_isolation ON %I
      USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
      WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)$p$, t);
  END LOOP;
END $$;

GRANT SELECT, INSERT, UPDATE, DELETE ON webhook_endpoints, webhook_deliveries, webhook_sends TO pulse_app;
GRANT SELECT, INSERT ON reminders_sent TO pulse_app;
