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
