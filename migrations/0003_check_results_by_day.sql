-- check_results devient une table partitionnée par jour (comme l'épisode 28 du
-- projet Go) : les vieilles vérifications partent un jour à la fois, par un DROP
-- de partition, sans lignes mortes ni VACUUM, et l'espace revient tout de suite.
-- Une clé unique d'une table partitionnée doit contenir la clé de partition :
-- la clé primaire devient (id, started_at).

ALTER TABLE check_results RENAME TO check_results_old;
ALTER INDEX check_results_latest_idx RENAME TO check_results_old_latest_idx;

CREATE TABLE check_results (
    id             uuid NOT NULL,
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
    PRIMARY KEY (id, started_at),
    FOREIGN KEY (tenant_id, monitor_id) REFERENCES monitors (tenant_id, id) ON DELETE CASCADE
) PARTITION BY RANGE (started_at);
CREATE INDEX check_results_latest_idx ON check_results (tenant_id, monitor_id, id DESC);

-- Les politiques sont sur la table mère : toute lecture ou écriture qui passe par
-- elle y est soumise. pulse_app n'a aucun droit direct sur les partitions.
ALTER TABLE check_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE check_results FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON check_results
    USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON check_results TO pulse_app;

-- Un filet : une vérification hors des jours prévus atterrit ici plutôt que d'échouer.
CREATE TABLE check_results_default PARTITION OF check_results DEFAULT;

-- Crée les partitions des jours qui viennent, et supprime celles qui ont dépassé la
-- rétention. Elle appartient à pulse_owner et s'exécute avec ses droits
-- (SECURITY DEFINER) : le worker, qui tourne en pulse_app, peut l'appeler sans
-- pouvoir créer ni supprimer de table lui-même. Renvoie le nombre de partitions supprimées.
CREATE FUNCTION maintain_check_partitions(keep_days integer, ahead_days integer DEFAULT 3)
RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
    d       date;
    part    record;
    dropped integer := 0;
BEGIN
    IF keep_days < 1 OR ahead_days < 1 OR ahead_days > 30 THEN
        RAISE EXCEPTION 'keep_days >= 1 et ahead_days entre 1 et 30';
    END IF;
    FOR i IN 0..ahead_days LOOP
        d := current_date + i;
        IF to_regclass('check_results_' || to_char(d, 'YYYYMMDD')) IS NULL THEN
            EXECUTE format('CREATE TABLE %I PARTITION OF check_results FOR VALUES FROM (%L) TO (%L)',
                'check_results_' || to_char(d, 'YYYYMMDD'), d, d + 1);
        END IF;
    END LOOP;
    FOR part IN
        SELECT c.relname FROM pg_inherits i
        JOIN pg_class c ON c.oid = i.inhrelid
        WHERE i.inhparent = 'check_results'::regclass AND c.relname ~ '^check_results_\d{8}$'
          AND to_date(substring(c.relname from 15), 'YYYYMMDD') < current_date - keep_days
    LOOP
        EXECUTE format('DROP TABLE %I', part.relname);
        dropped := dropped + 1;
    END LOOP;
    RETURN dropped;
END $$;
REVOKE ALL ON FUNCTION maintain_check_partitions(integer, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION maintain_check_partitions(integer, integer) TO pulse_app;

-- Une partition par jour qui a des vérifications, et les jours qui viennent ; puis la copie.
DO $$
DECLARE
    first date := least(current_date, coalesce((SELECT min(started_at)::date FROM check_results_old), current_date));
BEGIN
    FOR i IN 0..(current_date - first) LOOP
        EXECUTE format('CREATE TABLE %I PARTITION OF check_results FOR VALUES FROM (%L) TO (%L)',
            'check_results_' || to_char(first + i, 'YYYYMMDD'), first + i, first + i + 1);
    END LOOP;
END $$;
SELECT maintain_check_partitions(36500, 3);

-- Le propriétaire lit par-dessus sa propre politique, pour la copie seulement.
ALTER TABLE check_results_old NO FORCE ROW LEVEL SECURITY;
ALTER TABLE check_results NO FORCE ROW LEVEL SECURITY;
INSERT INTO check_results SELECT id, tenant_id, monitor_id, started_at, method, up, skipped, status_code,
    error, remote_address, dns_us, connect_us, tls_us, first_byte_us, total_us FROM check_results_old;
ALTER TABLE check_results FORCE ROW LEVEL SECURITY;
DROP TABLE check_results_old;
ALTER INDEX check_results_pkey1 RENAME TO check_results_pkey;
