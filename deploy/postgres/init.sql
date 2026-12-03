-- Runs once, when Postgres starts on an empty data folder.
-- One server on a laptop, and a database per service, with two roles each.

-- identity_owner runs the migrations, so it owns the tables.
-- identity_app is the running service. It owns nothing.
CREATE ROLE identity_owner LOGIN PASSWORD 'identity_owner';
CREATE ROLE identity_app LOGIN PASSWORD 'identity_app';
CREATE DATABASE identity OWNER identity_owner;

-- Only identity's own roles get into its database.
REVOKE ALL ON DATABASE identity FROM PUBLIC;
GRANT CONNECT ON DATABASE identity TO identity_app;

-- Whatever table the owner creates, the app may read and write its rows. Nothing more.
\connect identity
ALTER DEFAULT PRIVILEGES FOR ROLE identity_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO identity_app;

-- notify gets the same: its own database, an owner for migrations, an app role to run as.
\connect postgres
CREATE ROLE notify_owner LOGIN PASSWORD 'notify_owner';
CREATE ROLE notify_app LOGIN PASSWORD 'notify_app';
CREATE DATABASE notify OWNER notify_owner;
REVOKE ALL ON DATABASE notify FROM PUBLIC;
GRANT CONNECT ON DATABASE notify TO notify_app;
\connect notify
ALTER DEFAULT PRIVILEGES FOR ROLE notify_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO notify_app;

-- And monitor, the product itself: its own database, and its own two roles.
\connect postgres
CREATE ROLE monitor_owner LOGIN PASSWORD 'monitor_owner';
CREATE ROLE monitor_app LOGIN PASSWORD 'monitor_app';
CREATE DATABASE monitor OWNER monitor_owner;
REVOKE ALL ON DATABASE monitor FROM PUBLIC;
GRANT CONNECT ON DATABASE monitor TO monitor_app;
\connect monitor
ALTER DEFAULT PRIVILEGES FOR ROLE monitor_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO monitor_app;

-- And billing: the catalog and the subscriptions, with its own two roles.
\connect postgres
CREATE ROLE billing_owner LOGIN PASSWORD 'billing_owner';
CREATE ROLE billing_app LOGIN PASSWORD 'billing_app';
CREATE DATABASE billing OWNER billing_owner;
REVOKE ALL ON DATABASE billing FROM PUBLIC;
GRANT CONNECT ON DATABASE billing TO billing_app;
\connect billing
ALTER DEFAULT PRIVILEGES FOR ROLE billing_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO billing_app;

-- And entitlements: what each plan unlocks, and what each organization may do.
\connect postgres
CREATE ROLE entitlements_owner LOGIN PASSWORD 'entitlements_owner';
CREATE ROLE entitlements_app LOGIN PASSWORD 'entitlements_app';
CREATE DATABASE entitlements OWNER entitlements_owner;
REVOKE ALL ON DATABASE entitlements FROM PUBLIC;
GRANT CONNECT ON DATABASE entitlements TO entitlements_app;
\connect entitlements
ALTER DEFAULT PRIVILEGES FOR ROLE entitlements_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO entitlements_app;

-- And metering: what it must remember about each period. Its usage is in ClickHouse.
\connect postgres
CREATE ROLE metering_owner LOGIN PASSWORD 'metering_owner';
CREATE ROLE metering_app LOGIN PASSWORD 'metering_app';
CREATE DATABASE metering OWNER metering_owner;
REVOKE ALL ON DATABASE metering FROM PUBLIC;
GRANT CONNECT ON DATABASE metering TO metering_app;
\connect metering
ALTER DEFAULT PRIVILEGES FOR ROLE metering_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO metering_app;

-- And audit: every organization's trail of who did what.
\connect postgres
CREATE ROLE audit_owner LOGIN PASSWORD 'audit_owner';
CREATE ROLE audit_app LOGIN PASSWORD 'audit_app';
CREATE DATABASE audit OWNER audit_owner;
REVOKE ALL ON DATABASE audit FROM PUBLIC;
GRANT CONNECT ON DATABASE audit TO audit_app;
\connect audit
ALTER DEFAULT PRIVILEGES FOR ROLE audit_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO audit_app;
