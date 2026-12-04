-- Runs once, beside init.sql, when ClickHouse starts on an empty data folder.
-- A server that's running gets it once, by hand.
--
-- The dashboard reads Pulse's own numbers as grafana, a user that may only
-- read them: the changes and the two views made from them. Nothing else in
-- analytics, and nothing at all in any other database. readonly 2 means it
-- writes nothing, and may still set how long a query of its own may take.
CREATE USER grafana IDENTIFIED BY 'grafana' SETTINGS readonly = 2;
GRANT SELECT ON analytics.subscription_changes TO grafana;
GRANT SELECT ON analytics.mrr_changes TO grafana;
GRANT SELECT ON analytics.mrr_months TO grafana;
