-- Runs once, after init.sql and keys.sql, when Postgres starts on an empty
-- data folder. A server that's running gets it once, by hand.
--
-- One role per service that may delete old rows across every tenant. Nobody
-- logs in as it. In its service's database it owns one function, prune, and
-- may delete from the tables a retention rule names. The service can call
-- prune, and do nothing else as this role.
CREATE ROLE identity_pruner NOLOGIN BYPASSRLS;
CREATE ROLE notify_pruner NOLOGIN BYPASSRLS;
CREATE ROLE monitor_pruner NOLOGIN BYPASSRLS;
CREATE ROLE billing_pruner NOLOGIN BYPASSRLS;
CREATE ROLE entitlements_pruner NOLOGIN BYPASSRLS;
CREATE ROLE metering_pruner NOLOGIN BYPASSRLS;
CREATE ROLE audit_pruner NOLOGIN BYPASSRLS;

-- Each service's owner role, which runs its migrations, hands the function over.
GRANT identity_pruner TO identity_owner;
GRANT notify_pruner TO notify_owner;
GRANT monitor_pruner TO monitor_owner;
GRANT billing_pruner TO billing_owner;
GRANT entitlements_pruner TO entitlements_owner;
GRANT metering_pruner TO metering_owner;
GRANT audit_pruner TO audit_owner;
