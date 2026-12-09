# Mettre Pulse en production

Pulse en production, c'est trois choses : **une base Postgres**, **l'application**
(Next.js) et **le worker** (vérifications, alertes, ménage). L'application et le worker
peuvent tourner chez n'importe quel hébergeur de conteneurs ou de Node : Railway, Render,
Fly.io, un VPS… Ce guide se concentre sur la base, qui demande le plus de soin.

## 1. Les rôles de la base

Pulse utilise trois rôles, et la sécurité entre organisations en dépend :

| Rôle | Sert à | Règle |
|---|---|---|
| `pulse_owner` | migrations (`npm run migrate`) | possède les tables |
| `pulse_app` | application et worker | **ni propriétaire, ni superutilisateur, ni `BYPASSRLS`** : la Row-Level Security s'applique toujours à lui |
| `pulse_backup` | sauvegardes (`ops/backup.sh`) | lecture seule, `BYPASSRLS` (sinon `pg_dump` ne peut rien lire) |

`deploy/init-roles.sql` les crée (changez les mots de passe). Chaque `npm run migrate`
vérifie à la fin que `pulse_app` est bien soumis à la Row-Level Security, et échoue sinon.

### Neon

1. Créez un projet (Postgres 16 ou plus), dans la région la plus proche de votre application.
2. Dans l'éditeur SQL, avec le rôle propriétaire du projet, lancez `deploy/init-roles.sql`
   en remplaçant `CREATE DATABASE` par la base du projet (`neondb`), puis :
   `ALTER DATABASE neondb OWNER TO pulse_owner;` si votre rôle a le droit, sinon
   `GRANT ALL ON SCHEMA public TO pulse_owner;`.
3. Les rôles créés en SQL n'héritent pas des droits de `neon_superuser` : vérifiez avec
   `SELECT rolname, rolbypassrls FROM pg_roles WHERE rolname LIKE 'pulse_%';` que seul
   `pulse_backup` a `BYPASSRLS`. Si Neon refuse `BYPASSRLS` à `pulse_backup`, faites les
   sauvegardes avec le rôle propriétaire du projet.
4. URL : l'application et le worker prennent la chaîne **pooled** (hôte en `-pooler`),
   avec `DATABASE_PREPARE=false`. Les migrations et les sauvegardes prennent la chaîne
   **directe**.

### Supabase

1. Créez un projet. Dans le SQL Editor (rôle `postgres`), lancez `deploy/init-roles.sql`
   sans la ligne `CREATE DATABASE` : on utilise la base `postgres` du projet. Ajoutez
   `GRANT ALL ON SCHEMA public TO pulse_owner;`.
2. N'exposez pas ces tables par l'API REST de Supabase : Pulse n'en a pas besoin. Dans
   les réglages de l'API, retirez `public` des schémas exposés, ou mettez les tables dans
   un schéma à part.
3. URL : l'application et le worker passent par le pooler en **mode transaction**
   (port 6543) avec `DATABASE_PREPARE=false`. Les migrations et les sauvegardes passent
   par le pooler en **mode session** (port 5432 de l'hôte du pooler), ou par la connexion
   directe si votre réseau a l'IPv6.

### AWS RDS, Scaleway, OVH, ou un Postgres à vous

1. Postgres 16 ou plus. Connectez-vous avec l'utilisateur admin et lancez
   `deploy/init-roles.sql` tel quel.
2. Pas de pooler devant : `DATABASE_PREPARE` reste à `true`. Avec RDS Proxy ou PgBouncer
   en mode transaction, mettez-le à `false`.
3. Ajoutez `?sslmode=require` aux URL.

## 2. Les variables d'environnement

| Variable | Application | Worker | Valeur |
|---|---|---|---|
| `DATABASE_URL` | ✓ | ✓ | URL de `pulse_app` (pooled si possible) |
| `DATABASE_PREPARE` | ✓ | ✓ | `false` derrière un pooler en mode transaction |
| `DATABASE_POOL_SIZE` | ✓ | ✓ | connexions par processus, 10 par défaut |
| `MIGRATION_DATABASE_URL` | | ✓ | URL directe de `pulse_owner`, pour `npm run migrate` |
| `SESSION_SECRET` | ✓ | | `openssl rand -base64 32` |
| `APP_URL` | ✓ | ✓ | l'adresse publique, pour les liens des emails |
| `SMTP_URL`, `MAIL_FROM` | ✓ | ✓ | l'envoi des emails |
| `CHECK_RETENTION_DAYS` | | ✓ | jours de vérifications brutes gardés, 7 par défaut |
| `WORKER_CONCURRENCY` | | ✓ | visites simultanées, 50 par défaut |

`ALLOW_PRIVATE_TARGETS` ne doit **jamais** être à `1` en production : il désactive la
protection contre les requêtes vers votre propre réseau.

## 3. Déployer

```bash
docker build --target web    -t pulse-web .
docker build --target worker -t pulse-worker .
```

À chaque déploiement, dans cet ordre :

1. `docker run --env-file prod.env pulse-worker npx tsx scripts/migrate.mts`. Deux
   déploiements simultanés ne migrent pas en même temps (verrou dans la base).
2. Le worker : `pulse-worker`, **une ou plusieurs copies**. Elles se partagent le
   travail sans jamais faire deux fois la même vérification. À l'arrêt (SIGTERM), il
   finit ses visites en cours.
3. L'application : `pulse-web`, port 3000. Sonde de santé : `GET /api/health`
   (200 si la base répond, 503 sinon).

Sans Docker : `npm ci && npm run build`, puis `npm run migrate`, `npm start` et `npm run worker`.

## 4. Ce que fait le worker, chaque heure

- crée les partitions de vérifications des 3 prochains jours ;
- supprime celles qui ont plus de `CHECK_RETENTION_DAYS` jours, un `DROP` par jour, sans `VACUUM` ;
- purge les sessions, liens d'email, tentatives de connexion et clés d'idempotence
  expirés, et les notifications lues depuis plus de 90 jours.

Il le fait par la fonction `maintain_check_partitions`, qui appartient à `pulse_owner` :
`pulse_app` peut l'appeler sans pouvoir créer ni supprimer de table lui-même.

## 5. Sauvegardes et exercice de restauration

Neon, Supabase et RDS font leurs propres sauvegardes avec restauration à un instant
donné : activez-les. En plus, gardez une copie à vous, hors de chez l'hébergeur :

```bash
BACKUP_DATABASE_URL=postgres://pulse_backup:...@hôte/pulse sh ops/backup.sh
```

Et **une fois par mois**, vérifiez qu'elle revient entière, dans un Postgres jetable :

```bash
DRILL_ADMIN_URL=postgres://postgres:...@localhost:5432/postgres sh ops/drill.sh
```

L'exercice contrôle la somme du fichier, les migrations, la Row-Level Security, qu'aucun
moniteur n'est orphelin et que `pulse_app` ne voit rien sans organisation. La CI le
lance à chaque push.
