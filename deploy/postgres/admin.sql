-- Runs once, beside init.sql, when Postgres starts on an empty data folder. A
-- server that's running gets it once, by hand.
--
-- admin keeps Pulse's own staff, their sessions, and their accesses to
-- customers' accounts. No customer data: it asks the services that own it.
\connect postgres
CREATE ROLE admin_owner LOGIN PASSWORD 'admin_owner';
CREATE ROLE admin_app LOGIN PASSWORD 'admin_app';
CREATE DATABASE admin OWNER admin_owner;
REVOKE ALL ON DATABASE admin FROM PUBLIC;
GRANT CONNECT ON DATABASE admin TO admin_app;
\connect admin
ALTER DEFAULT PRIVILEGES FOR ROLE admin_owner IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO admin_app;
