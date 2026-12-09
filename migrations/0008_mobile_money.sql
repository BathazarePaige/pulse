-- Paiement par Mobile Money (Tara : Orange Money, MTN MoMo, Wave… et carte), mois
-- par mois. Pas d'abonnement qui se renouvelle seul : Pulse émet une facture, le
-- client la paie par un lien, et le paiement prolonge le plan d'autant de mois.

CREATE TABLE mm_invoices (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    number      text NOT NULL,
    plan        text NOT NULL,
    months      int NOT NULL CHECK (months BETWEEN 1 AND 12),
    amount_xaf  int NOT NULL CHECK (amount_xaf > 0),
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'paid', 'expired')),
    payment_url text,
    payment_id  text UNIQUE, -- l'id du paiement chez Tara : un paiement ne compte qu'une fois
    paid_until  timestamptz,
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    paid_at     timestamptz,
    UNIQUE (tenant_id, number)
);
ALTER TABLE mm_invoices ENABLE ROW LEVEL SECURITY;
ALTER TABLE mm_invoices FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON mm_invoices
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Ce qui retrouve une facture depuis un webhook, qui arrive sans organisation. Le jeton
-- (haché) est dans l'adresse du webhook : Tara ne signe pas encore ses notifications de
-- façon documentée, et le paiement est de toute façon reconfirmé auprès de Tara.
CREATE TABLE mm_webhook_keys (
    invoice_id uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL
);

GRANT SELECT, INSERT, UPDATE ON mm_invoices TO pulse_app;
GRANT SELECT, INSERT ON mm_webhook_keys TO pulse_app;
