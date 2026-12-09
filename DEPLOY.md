# Mettre Pulse en production

Pulse en production, c'est trois choses : **une base Postgres**, **l'application**
(Next.js) et **le worker** (vérifications, alertes, webhooks, rapports, ménage). L'application et le worker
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

### AWS RDS, Scaleway, OVH (Postgres géré)

1. Postgres 16 ou plus. Connectez-vous avec l'utilisateur admin et lancez
   `deploy/init-roles.sql` tel quel.
2. Pas de pooler devant : `DATABASE_PREPARE` reste à `true`. Avec RDS Proxy ou PgBouncer
   en mode transaction, mettez-le à `false`.
3. Ajoutez `?sslmode=require` aux URL.

### Un Postgres à vous, sur votre serveur (le choix retenu)

Tout ce qu'un hébergeur géré fait pour vous est ici à votre charge : chiffrement, accès
réseau, sauvegardes continues, mises à jour. Comptez une machine dédiée (ou au moins un
disque dédié) avec 2 Go de RAM pour commencer.

**Installer** (Debian ou Ubuntu, dépôt officiel du projet Postgres) :

```bash
sudo apt install -y postgresql-common
sudo /usr/share/postgresql-common/pgdg/apt.postgresql.org.sh
sudo apt install -y postgresql-17
sudo -u postgres psql -f deploy/init-roles.sql   # après avoir changé les mots de passe
```

Ou avec Docker : `docker-compose.yml` lance `postgres:17` avec les rôles. Gardez alors
le volume de données sur un disque à vous, pas dans le conteneur.

**`postgresql.conf`** (dans `/etc/postgresql/17/main/`) :

```ini
listen_addresses = 'localhost,10.0.0.5'   # l'adresse privée, jamais 0.0.0.0 sur Internet
password_encryption = scram-sha-256
ssl = on                                   # certificat Let's Encrypt ou interne
max_connections = 100                      # ≥ (copies de l'app + du worker) × DATABASE_POOL_SIZE + 10
shared_buffers = 512MB                     # environ 25 % de la RAM
effective_cache_size = 1536MB              # environ 75 % de la RAM
wal_level = replica                        # pour les sauvegardes continues
log_min_duration_statement = 500ms         # les requêtes lentes dans le journal
```

**`pg_hba.conf`** : n'autorisez que les machines de l'application et du worker, en TLS.

```
hostssl  pulse     pulse_app,pulse_owner  10.0.0.0/24   scram-sha-256
hostssl  pulse     pulse_backup           10.0.0.9/32   scram-sha-256
```

Fermez le port 5432 au pare-feu pour tout le reste (`ufw allow from 10.0.0.0/24 to any port 5432`).
Les URL prennent `?sslmode=verify-full` si le certificat est signé, `require` sinon.

**Pooler** : inutile au départ. Au-delà de quelques copies de l'application, mettez
PgBouncer en mode transaction devant, et `DATABASE_PREPARE=false`.

**Sauvegardes continues** : un Postgres à vous n'a pas de restauration à un instant
donné tout seul. Installez [pgBackRest](https://pgbackrest.org) (ou WAL-G) vers un
stockage objet hors de la machine (S3, Scaleway Object Storage, Backblaze B2…) :
archivage des WAL en continu, une sauvegarde complète par semaine, une différentielle
par jour. Gardez aussi le `pg_dump` quotidien de `ops/backup.sh` (section 5), et
l'exercice de restauration mensuel.

**Mises à jour** : les versions mineures (`apt upgrade`, redémarrage de Postgres) tous
les trimestres au moins, pour les correctifs de sécurité. Les versions majeures avec
`pg_upgradecluster`, après un exercice de restauration sur la nouvelle version.

**Surveillance** : `GET /api/health` de l'application dit si la base répond. Surveillez
aussi l'espace disque (les vérifications en prennent le plus, voir
`CHECK_RETENTION_DAYS`) et l'âge du dernier WAL archivé par pgBackRest.

## 2. Les variables d'environnement

| Variable | Application | Worker | Valeur |
|---|---|---|---|
| `DATABASE_URL` | ✓ | ✓ | URL de `pulse_app` (pooled si possible) |
| `DATABASE_PREPARE` | ✓ | ✓ | `false` derrière un pooler en mode transaction |
| `DATABASE_POOL_SIZE` | ✓ | ✓ | connexions par processus, 10 par défaut |
| `MIGRATION_DATABASE_URL` | | ✓ | URL directe de `pulse_owner`, pour `npm run migrate` |
| `SESSION_SECRET` | ✓ | | `openssl rand -base64 32` |
| `ENCRYPTION_KEY` | ✓ | | `openssl rand -base64 32`. Chiffre les secrets de double authentification. **À sauvegarder à part de la base** : sans elle, plus personne ne peut se connecter avec son code |
| `AUDIT_SIGNING_KEY` | ✓ | ✓ | `openssl rand -base64 32`. Signe chaque jour le journal d'audit. Gardez-la hors de la base, et ne la changez pas sans garder l'ancienne clé publique pour vérifier les vieux exports |
| `STRIPE_SECRET_KEY` | ✓ | | clé **restreinte** (`rk_…`) de Stripe, voir section 6 |
| `STRIPE_WEBHOOK_SECRET` | ✓ | | secret de l'endpoint de webhook (`whsec_…`) |
| `TARA_API_KEY`, `TARA_BUSINESS_ID` | ✓ | ✓ | Mobile Money par Tara, voir section 7 |
| `APP_URL` | ✓ | ✓ | l'adresse publique, pour les liens des emails et le retour du SSO (`APP_URL/sso/callback`) |
| `SMTP_URL`, `MAIL_FROM` | ✓ | ✓ | l'envoi des emails |
| `CHECK_RETENTION_DAYS` | | ✓ | jours de vérifications brutes gardés, 7 par défaut |
| `ANALYTICS_RETENTION_DAYS` | | ✓ | jours d'agrégats horaires gardés (disponibilité, p50/p95), 400 par défaut |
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
- signe un point de contrôle sur le journal d'audit de chaque organisation qui a avancé (une fois par jour) ;
- supprime celles qui ont plus de `CHECK_RETENTION_DAYS` jours, un `DROP` par jour, sans `VACUUM` ;
- purge les sessions, connexions en attente de code, liens d'email, tentatives de connexion et clés d'idempotence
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

## 6. Facturation (Stripe Billing)

1. Dans Stripe, travaillez d'abord dans une **sandbox** (Dashboard → Sandboxes), pas en live.
2. Créez une **clé restreinte** avec : Customers (écriture), Checkout Sessions (écriture),
   Customer portal (écriture), Subscriptions (lecture), Prices et Products (écriture pour
   l'étape suivante, lecture ensuite), Invoices (lecture), Charges (lecture).
3. Créez les produits et les prix : `STRIPE_SECRET_KEY=… npm run stripe:setup`. Relancer ne
   crée rien de plus ; un prix changé dans `src/lib/billing/plans.ts` crée un nouveau prix,
   les abonnés existants gardent l'ancien.
4. **Portail client** (Settings → Billing → Customer portal) : autorisez le changement de
   plan entre les trois produits Pulse, la résiliation en fin de période, la mise à jour
   de la carte et l'historique des factures.
5. **Webhook** : endpoint `https://votre-domaine/api/stripe/webhook`, avec ces événements
   et seulement eux : `checkout.session.completed`, `customer.subscription.created`,
   `customer.subscription.updated`, `customer.subscription.deleted`,
   `customer.subscription.paused`, `customer.subscription.resumed`, `invoice.paid`,
   `invoice.payment_failed`, `charge.dispute.created`, `charge.refunded`,
   `radar.early_fraud_warning.created`. Son secret va dans `STRIPE_WEBHOOK_SECRET`.
   En local : `stripe listen --forward-to localhost:3000/api/stripe/webhook`.
6. **Relances** (Settings → Billing → Subscriptions and emails) : réessais intelligents, et
   après le dernier essai, passer l'abonnement en **unpaid** (pas « annuler ») : Pulse
   suspend alors l'organisation, et la rouvre au paiement.
7. **Taxes** : les produits portent le code fiscal SaaS. Pour facturer la TVA, activez
   Stripe Tax et ajoutez vos enregistrements (pays où vous êtes immatriculé) avant de
   mettre `automatic_tax` dans `startCheckout` : sans enregistrement actif, Stripe ne
   collecte rien, sans erreur.

## 7. Mobile Money (Tara)

1. Dans le dashboard Tara, générez la clé de **sandbox** d'abord (même adresse d'API : le
   mode sandbox se règle côté Tara, par business), puis celle de production.
2. `TARA_API_KEY` et `TARA_BUSINESS_ID` sur l'application et le worker. La clé reste côté
   serveur : avec le businessId, elle permet des virements sortants.
3. `APP_URL` en **https** : chaque facture donne à Tara l'adresse
   `APP_URL/api/tara/webhook?invoice=…&token=…`, et Tara n'appelle que du https.
4. Tara ne signe pas ses webhooks de façon documentée, et ne les renvoie pas tout seul.
   Pulse ne croit donc pas un webhook : il redemande le statut à Tara
   (`/transactions/status`) avant de compter un paiement, et le jeton de l'adresse retrouve
   la facture. Si un webhook se perd, le bouton « Vérifier le paiement » de la page
   Facturation fait la même chose, ou « renvoyer le webhook » dans le dashboard Tara.
5. Demandez à Tara la spécification de leur signature HMAC : quand elle existe, on
   l'ajoutera à `src/app/api/tara/webhook/route.ts` en plus de la reconfirmation.
