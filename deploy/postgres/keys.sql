-- Runs once, after init.sql, when Postgres starts on an empty data folder. A
-- server that's running already gets it once, by hand.
-- The two services that seal secrets keep their data keys in a database of
-- their own, with roles of their own: apart from the data, and backed up apart.
\connect postgres
CREATE ROLE identity_keys_owner LOGIN PASSWORD 'identity_keys_owner';
CREATE ROLE identity_keys_app LOGIN PASSWORD 'identity_keys_app';
CREATE DATABASE identity_keys OWNER identity_keys_owner;
REVOKE ALL ON DATABASE identity_keys FROM PUBLIC;
GRANT CONNECT ON DATABASE identity_keys TO identity_keys_app;
\connect identity_keys
ALTER DEFAULT PRIVILEGES FOR ROLE identity_keys_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO identity_keys_app;

\connect postgres
CREATE ROLE notify_keys_owner LOGIN PASSWORD 'notify_keys_owner';
CREATE ROLE notify_keys_app LOGIN PASSWORD 'notify_keys_app';
CREATE DATABASE notify_keys OWNER notify_keys_owner;
REVOKE ALL ON DATABASE notify_keys FROM PUBLIC;
GRANT CONNECT ON DATABASE notify_keys TO notify_keys_app;
\connect notify_keys
ALTER DEFAULT PRIVILEGES FOR ROLE notify_keys_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO notify_keys_app;
