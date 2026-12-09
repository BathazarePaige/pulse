-- Facturation : l'abonnement de chaque organisation, tenu par Stripe Billing.
-- Pulse en garde une copie pour décider vite (plan, statut), et la met à jour par
-- les webhooks de Stripe. Le catalogue (plans, limites) est dans le code.

CREATE TABLE billing_accounts (
    tenant_id              uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    provider               text NOT NULL DEFAULT 'stripe' CHECK (provider IN ('stripe', 'mobile_money')),
    plan                   text NOT NULL DEFAULT 'free',
    -- none : jamais abonné. Les autres sont ceux de Stripe, plus suspended (impayé au bout des relances).
    status                 text NOT NULL DEFAULT 'none',
    stripe_customer_id     text UNIQUE,
    stripe_subscription_id text UNIQUE,
    current_period_end     timestamptz,
    cancel_at_period_end   boolean NOT NULL DEFAULT false,
    trial_used             boolean NOT NULL DEFAULT false,
    suspended_at           timestamptz,
    updated_at             timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE billing_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON billing_accounts
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Un webhook arrive sans organisation : ce qui retrouve l'organisation d'un client
-- Stripe, sans rien d'autre (comme api_key_prefixes).
CREATE TABLE billing_customers (
    stripe_customer_id text PRIMARY KEY,
    tenant_id          uuid NOT NULL UNIQUE REFERENCES organizations (id) ON DELETE CASCADE
);

-- Les événements Stripe déjà traités : Stripe peut envoyer deux fois le même.
CREATE TABLE stripe_events (
    id           text PRIMARY KEY,
    type         text NOT NULL,
    received_at  timestamptz NOT NULL DEFAULT now()
);

GRANT SELECT, INSERT, UPDATE ON billing_accounts TO pulse_app;
GRANT SELECT, INSERT ON billing_customers, stripe_events TO pulse_app;
GRANT DELETE ON stripe_events TO pulse_app;

-- Une organisation suspendue (impayé au bout des relances) n'a plus de vérifications.
-- Sur organizations, sans RLS : le planificateur la lit pour toutes à la fois.
ALTER TABLE organizations ADD COLUMN suspended_at timestamptz;
