-- Les deux rôles de Pulse. À lancer une fois, en superutilisateur, avant npm run migrate.
-- pulse_owner possède les tables et applique les migrations.
-- pulse_app est le rôle de l'application et du worker : il n'est pas propriétaire,
-- donc les politiques de Row-Level Security s'appliquent toujours à lui.
CREATE ROLE pulse_owner LOGIN PASSWORD 'owner';
CREATE ROLE pulse_app LOGIN PASSWORD 'app';
CREATE DATABASE pulse OWNER pulse_owner;
-- pulse_backup lit tout, pour pg_dump, et n'écrit rien. Il lui faut BYPASSRLS :
-- la Row-Level Security est forcée même pour le propriétaire des tables.
CREATE ROLE pulse_backup LOGIN PASSWORD 'backup' BYPASSRLS;
GRANT pg_read_all_data TO pulse_backup;
