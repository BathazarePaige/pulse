-- Les alertes : quand un moniteur tombe ou revient, l'équipe le sait, par email
-- et dans la boîte de réception de l'application. Reprend le service notify du
-- projet Go (notifications, deliveries, sends, preferences, inbox).

-- Une vérification ratée n'est pas une panne : un paquet perdu, un serveur qui
-- redémarre. Un moniteur est down après confirm_after échecs de suite (2 par défaut).
ALTER TABLE monitors
    ADD COLUMN confirm_after integer NOT NULL DEFAULT 2 CHECK (confirm_after BETWEEN 1 AND 5),
    ADD COLUMN failures integer NOT NULL DEFAULT 0,
    ADD COLUMN failing_since timestamptz;

-- Quelque chose à faire savoir : une ligne, quel que soit le nombre de destinataires.
-- data est ce dont le modèle de message a besoin.
CREATE TABLE notifications (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    kind       text NOT NULL,
    data       jsonb NOT NULL,
    -- Les alertes qui arrivent avant cette heure la rejoignent. NULL : elle est complète.
    open_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_open_idx ON notifications (tenant_id, kind, open_until)
    WHERE open_until IS NOT NULL;
ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE notifications FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON notifications
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Une notification, pour une personne, sur un canal. Envoyée une fois, ou en échec
-- définitif, et dans les deux cas elle le dit.
CREATE TABLE deliveries (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL,
    notification_id uuid NOT NULL REFERENCES notifications ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    channel         text NOT NULL CHECK (channel IN ('email', 'inbox')),
    address         text NOT NULL,
    status          text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'failed')),
    attempts        integer NOT NULL DEFAULT 0,
    error           text,
    sent_at         timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (notification_id, user_id, channel)
);
ALTER TABLE deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE deliveries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON deliveries
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Quand chaque livraison pas encore partie est due. Seulement des IDs et des heures,
-- lus par un expéditeur qui travaille pour toutes les organisations : pas de
-- politique, comme schedule. Réclamer une livraison repousse due_at : c'est le bail.
CREATE TABLE sends (
    delivery_id uuid PRIMARY KEY REFERENCES deliveries ON DELETE CASCADE,
    tenant_id   uuid NOT NULL,
    due_at      timestamptz NOT NULL
);
CREATE INDEX sends_due_idx ON sends (due_at);

-- Ce qu'une personne a coupé, ou rallumé : un sujet, sur un canal. Pas de ligne :
-- la valeur par défaut, qui est « activé ».
CREATE TABLE preferences (
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    topic      text NOT NULL,
    channel    text NOT NULL CHECK (channel IN ('email', 'inbox')),
    enabled    boolean NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id, topic, channel)
);
ALTER TABLE preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE preferences FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON preferences
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

-- Ce qu'une personne voit dans Pulse : un titre, un texte, et si elle l'a lu.
CREATE TABLE inbox (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL,
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    notification_id uuid NOT NULL REFERENCES notifications ON DELETE CASCADE,
    title           text NOT NULL,
    body            text NOT NULL,
    read_at         timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX inbox_person_idx ON inbox (tenant_id, user_id, id DESC);
ALTER TABLE inbox ENABLE ROW LEVEL SECURITY;
ALTER TABLE inbox FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON inbox
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);

GRANT SELECT, INSERT, UPDATE, DELETE ON notifications, deliveries, sends, preferences, inbox TO pulse_app;
