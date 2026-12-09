# Pulse en Next.js

Réécriture en TypeScript, React et Next.js 16 (App Router) du backend Go
[dev-marker/pulse](https://github.com/dev-marker/pulse). Cette première étape porte
le **cœur produit** : comptes, organisations, équipe, moniteurs, vérifications HTTP,
planification, clés API et l'API publique `/v1/monitors`. Elle ajoute aussi l'interface
web, que le projet Go n'avait pas.

## Démarrer

```bash
npm install
docker compose up -d          # Postgres, avec les rôles pulse_owner et pulse_app
cp .env.example .env.local    # puis ALLOW_PRIVATE_TARGETS=1 pour surveiller localhost
npm run migrate               # crée le schéma
npm run dev                   # l'application, sur http://localhost:3000
npm run worker                # dans un 2e terminal : les vérifications planifiées
```

Sans Docker, lancez `deploy/init-roles.sql` en superutilisateur sur votre Postgres (16 ou plus).

Pour la production (Neon, Supabase, RDS…), voir [DEPLOY.md](DEPLOY.md).

Les emails (alertes, vérification, mot de passe oublié, invitation) partent par SMTP si
`SMTP_URL` est renseigné (Resend, Postmark, SES, Brevo… donnent tous une URL SMTP). Sinon
ils sont écrits dans le journal du worker ou du serveur, ligne `[mail]`.

Tests : `npm test` (81 tests ; ceux d'intégration ont besoin de la base migrée).

## Alertes

Quand un moniteur tombe ou revient, chaque membre de l'organisation est prévenu par email
et dans Pulse (page Notifications, avec un compteur dans l'en-tête).

- **Pas de fausse alerte** : un moniteur n'est down qu'après N échecs de suite (2 par
  défaut, réglable de 1 à 5 par moniteur). Une réussite le remet up tout de suite.
- **Regroupement** : une alerte attend 20 s qu'une autre la rejoigne, et chaque nouvelle
  relance l'attente, jusqu'à 2 min. Cinquante moniteurs qui tombent ensemble font un seul message.
- **Livraisons fiables** : chaque email est une livraison enregistrée, réessayée après
  10 s, 30 s, 2 min, 10 min, 30 min puis 1 h, avant d'être marquée en échec.
- **Préférences** : chacun coupe l'email ou la notification dans Pulse pour lui-même,
  dans Notifications → Réglages.

## Autres messages

Par le même système (email + Pulse, mêmes reprises), chacun à ceux qu'il concerne :

- **Facturation** (owners, ne se coupe pas) : paiement Stripe échoué, organisation
  suspendue pour impayé puis rétablie, et pour le Mobile Money, rappels 7 jours et la veille
  de la fin de la période payée.
- **Quotas et intégrations** (owners et admins) : 80 % et 100 % du quota de vérifications,
  webhook désactivé.
- **Rapport hebdomadaire** (tous, se coupe) : le lundi à partir de 7 h UTC, disponibilité,
  temps de réponse moyen et pannes de la semaine, moniteur par moniteur.

Chacun part une seule fois (table `reminders_sent` pour les rappels et le rapport).

## Rapports et analytics

- **Agrégats horaires** par moniteur (`check_stats_hourly`), écrits dans la transaction de
  chaque vérification : nombre, réussites, temps moyen, et un histogramme des temps qui
  s'additionne d'heure en heure, d'où les **p50 et p95** sur n'importe quelle période. Ils
  restent 400 jours (`ANALYTICS_RETENTION_DAYS`), bien après la purge des vérifications brutes.
- **Page d'un moniteur** : disponibilité et temps de réponse (p50, p95) sur 24 heures,
  7 jours ou 30 jours, avec survol et tableau des données.
- **API** : `GET /v1/monitors/{id}/report` et `GET /v1/report` (toute l'organisation),
  paramètres `from`, `to` (ISO 8601) et `bucket` (`hour`, 31 jours au plus, ou `day`, 400 jours).
- **Chiffres internes** de l'équipe Pulse : `npm run metrics [-- 30] [--json]` donne les
  abonnés payants par plan, le MRR (Stripe en euros, Mobile Money en FCFA), les essais en
  cours, la conversion des essais et le churn sur la période.

## Webhooks sortants

Page **Webhooks** (owners et admins, permission `webhooks:manage`) : jusqu'à 10 URL par organisation.

- **Événements** : `monitor.down`, `monitor.up`, `monitor.created`, `monitor.updated`,
  `monitor.deleted`, `quota.reached`, au choix (aucun coché : tous). Émis dans la transaction
  du changement : un événement existe si et seulement si le changement a eu lieu.
- **Signature [Standard Webhooks](https://www.standardwebhooks.com/)** : en-têtes `webhook-id`,
  `webhook-timestamp`, `webhook-signature` (`v1,` + HMAC-SHA256 en base64, secret `whsec_…`).
  Les bibliothèques Standard Webhooks ou Svix les vérifient telles quelles. Le secret est
  chiffré en base et montré une seule fois ; une rotation garde l'ancien 24 h (deux signatures).
- **Reprises** : 5 s, 5 min, 30 min, 2 h, 5 h, 10 h, 10 h, avec le même `webhook-id`.
  Un endpoint qui perd 5 livraisons de suite et échoue depuis 5 jours est désactivé, et les
  owners et admins prévenus.
- **Journal des livraisons** (30 jours) : réponse, erreur, corps envoyé, bouton Renvoyer, et
  un événement `webhook.test` pour essayer.
- **Garde anti-SSRF** : https obligatoire, adresses privées refusées à la création et à
  chaque envoi, aucune redirection suivie, 5 s au plus.

## Double authentification

Chacun l'active dans **Sécurité** (en-tête) : QR code à scanner avec une application
(Google Authenticator, 1Password, Authy, Bitwarden…), confirmation par un code, puis dix
codes de secours affichés une seule fois. Ensuite, la connexion se fait en deux temps :
le mot de passe, puis le code à six chiffres ou un code de secours.

- Le secret est chiffré en base (AES-256-GCM, clé `ENCRYPTION_KEY`), les codes de secours
  sont hashés et ne servent qu'une fois, un code de l'application non plus.
- Les essais de code comptent sur les mêmes limites que les mots de passe.
- Désactiver ou régénérer les codes de secours demande un code valide, pas seulement la session.
- La session retient si un second facteur a été vérifié (`second_factor`), pour que le SSO
  et les organisations qui l'exigent puissent s'en servir.

## SSO par organisation

Un owner branche le fournisseur d'identité de l'organisation dans **SSO** (en-tête) :
issuer OpenID Connect, client ID et secret, rôle donné à la première connexion, domaines
d'email acceptés. Chez le fournisseur, l'adresse de redirection est `APP_URL/sso/callback`.
Les membres se connectent depuis la page de connexion, avec le slug de l'organisation.

- Flux code + PKCE, `state` à usage unique (10 min) et `nonce` ; l'ID token est vérifié
  (signature, issuer, audience, expiration) avec `openid-client`. L'email doit être vérifié
  par le fournisseur.
- La première connexion crée le compte (sans mot de passe) et l'adhésion. Le lien se fait
  ensuite par le `sub` du fournisseur, qui ne change pas quand l'email change. Une adresse
  qui a déjà un compte Pulse hors de l'organisation n'est pas reprise.
- **SSO obligatoire** : le mot de passe n'ouvre plus l'organisation, sauf pour les owners,
  et les sessions par mot de passe des autres membres sont fermées.
- L'issuer est une adresse tapée par un client : toutes les requêtes vers lui passent par
  la garde anti-SSRF de la sonde (`src/lib/guarded-fetch.ts`). Le secret est chiffré en base.

## Journal d'audit

Page **Journal** (owners et admins, permission `audit:read`) et API `GET /v1/audit/entries`
(curseur, filtres `action` et `actor`). Sont tracés : création de l'organisation, connexions,
invitations, arrivées, changements de rôle, retraits, clés API, moniteurs (avec l'avant/après
de chaque réglage), SSO, et l'export lui-même. Chaque entrée dit qui (personne ou clé API),
quoi, sur quoi, quand et depuis quelle adresse.

- Écrite **dans la même transaction** que l'action : pas d'action sans trace, pas de trace
  sans action. Un champ dont le nom ressemble à un secret est refusé.
- **Chaîne de hash par organisation** (SHA-256 de l'entrée précédente + l'entrée), et un
  trigger qui refuse toute modification ou suppression, même au propriétaire des tables.
- **Point de contrôle signé** (Ed25519, `AUDIT_SIGNING_KEY`) chaque jour par le worker.
- **Export vérifiable hors ligne** : `GET /v1/audit/export`, puis
  `npm run audit:verify -- pulse-audit-AAAA-MM-JJ.json`.

## Facturation

Page **Facturation** (owners). Plans Gratuit, Starter (9 €), Pro (29 €) et Business (99 €)
par mois, ou à l'année, avec 14 jours d'essai la première fois. Le catalogue et les limites
sont dans `src/lib/billing/plans.ts`.

- **Stripe Billing** : Stripe Checkout pour s'abonner, le portail client de Stripe pour
  changer de carte ou de plan, résilier, et retrouver ses factures.
- **Webhooks** (`/api/stripe/webhook`) : signature vérifiée, chaque événement traité une
  seule fois, et l'abonnement relu chez Stripe plutôt que pris dans l'événement (les
  événements arrivent dans le désordre).
- **Impayé** : pendant les relances de Stripe, le plan reste. Au bout (`unpaid`),
  l'organisation est **suspendue** : plus de vérifications jusqu'au paiement, puis tout repart.
- Changements de plan, de statut, suspensions, factures payées ou ratées, litiges : dans le journal d'audit.
- **Mobile Money** (Tara by Dikalo) : pas de prélèvement. L'owner paie 1, 3, 6 ou 12 mois
  d'avance en FCFA (5 900, 19 000 ou 65 000 FCFA par mois), par l'un des trois canaux Tara :
  - **Sur mon téléphone** : demande push (`/mobilepay`) à valider avec son code, ou page Wave
    (`network: "wave"`, `authUrl`). Champ multi-pays (Cameroun, Côte d'Ivoire, Sénégal, Gabon,
    Congo, RD Congo, Bénin, Burkina Faso, Guinée) : pays détecté quand on colle un numéro
    avec son indicatif, opérateur reconnu à son préfixe et montré en grand, sélecteur de
    secours si le préfixe est inconnu. Numéro envoyé en E.164 sans `+`. RD Congo et Guinée
    (CDF, GNF) passent par la carte ou la page web tant qu'un taux n'est pas fixé.
  - **Carte bancaire** (`cardLink`) et **page web Tara** (`generalLink` : PayPal, carte…).
  Chaque paiement est relu auprès de Tara (`/transactions/status`) avant de compter : un
  webhook ne suffit jamais. Le webhook est en HTTPS, retrouvé par un jeton haché propre à la
  facture. Le paiement prolonge le plan ; à l'échéance (plus 3 jours de grâce), l'organisation
  repasse au plan gratuit.
- Configuration : DEPLOY.md, sections 6 et 7.

## Droits par plan, usage et quotas

- **Limites du plan** (moniteurs, intervalle minimum, membres et invitations, SSO) :
  vérifiées côté serveur à chaque création ou modification. Un refus est un `402` dont le
  problem+json dit la limite (`entitlement`, `limit`) et le plan qui la lève (`upgrade`).
- **Usage** : chaque vérification compte une fois, dans des compteurs par heure écrits dans
  la transaction du résultat. La page Facturation montre le mois en cours face au plan,
  et les vérifications jour par jour ; l'API aussi : `GET /v1/usage`.
- **Quota mensuel de vérifications** : au journal d'audit à 80 % et 100 % (`quota.reached`),
  10 % de marge, puis les vérifications sont sautées jusqu'au mois suivant ou à un plan au-dessus.
  Une vérification lancée à la main reçoit alors un `402`.
- **Limites de débit de l'API** : un seau de jetons par clé et un par organisation, selon
  le plan, dans Postgres. En-têtes `RateLimit-Policy` et `RateLimit` sur chaque réponse,
  `429` avec `Retry-After` au-delà. Lancer une vérification coûte 10 jetons, exporter le
  journal 50. Si le limiteur tombe, l'API continue sans limite plutôt que de s'arrêter.
- **Exceptions par organisation**, posées à la main et notées au journal d'audit :
  `npm run entitlements:set -- <slug> monitors 500 "client pilote"` (`--remove` pour l'enlever,
  sans clé pour lister). Passe par `MIGRATION_DATABASE_URL` : l'application ne peut que les lire.

## Ce qui a été porté, et où

| Go | Next.js |
|---|---|
| `internal/identity` (auth, sessions, membres, invitations, clés API) | `src/lib/identity/*` |
| `internal/identity/password` (argon2id, RFC 9106) | `src/lib/identity/password.ts`, même format de hash : les hashes Go restent valides |
| throttle de connexion dans Redis (5 par email, 20 par adresse, 15 min) | table `login_attempts` dans Postgres |
| `internal/platform/authz` (rôles owner/admin/member, « ne pas donner plus que ce qu'on a ») | `src/lib/authz.ts` |
| Row-Level Security par tenant, `app.tenant_id` | identique : `migrations/0001_init.sql`, `withTenant()` dans `src/lib/db.ts` |
| `internal/monitor` (validation, CRUD, pagination par curseur) | `src/lib/monitor/store.ts`, `monitor.ts` |
| `internal/monitor/probe` (HEAD puis GET, timings DNS/connexion/TLS/1er octet, 3 redirections) | `src/lib/monitor/probe.ts` |
| `internal/platform/egress` (garde anti-SSRF, plages IANA) | `src/lib/monitor/egress.ts` |
| scheduler + file JetStream + workers prober + partage équitable par tenant | `src/lib/monitor/scheduler.ts` : table `schedule`, `FOR UPDATE SKIP LOCKED`, quota par tenant et par lot |
| gateway + `api/openapi.yaml` (`/v1/monitors…`, Bearer `pulse_…`, problem+json, Idempotency-Key, PUT déprécié) | `src/app/v1/**/route.ts` |
| cookie de session de la gateway (httpOnly, SameSite=Lax) | `src/lib/session.ts` |
| confirmation des pannes (`confirm_after`, `failures`, `failing_since`) | `judge()` et `record()` dans `src/lib/monitor/store.ts` |
| `internal/identity` 2FA (TOTP, codes de secours, `FinishLogIn`) | `src/lib/identity/totp.ts`, `two-factor.ts`, `finishLogIn()` dans `auth.ts` |
| `internal/identity` SSO (`StartSSO`/`FinishSSO`, connexions, `PasswordAllowed`) | `src/lib/identity/sso.ts`, `src/app/sso/*` |
| `internal/audit` (chaîne de hash, points de contrôle Ed25519, export, vérification) et `internal/platform/audit` | `src/lib/audit/*`, `scripts/audit-verify.mts`, écrit dans la transaction de l'action au lieu de passer par NATS |
| `internal/billing` (catalogue, abonnements, essais, prorata, factures, relances, Temporal) | Stripe Billing : `src/lib/billing/*`, `src/app/api/stripe/webhook` |
| `internal/entitlements`, `internal/metering`, limites de la gateway (Redis) | `src/lib/billing/entitlements.ts`, `usage.ts`, `src/lib/api/ratelimit.ts`, tout dans Postgres |
| `internal/analytics` (ClickHouse) et les chiffres internes de l'épisode 29 | `src/lib/analytics/*` : agrégats horaires dans Postgres, `scripts/metrics.mts` |
| `internal/webhooks` (Standard Webhooks, reprises, désactivation) | `src/lib/webhooks/*`, envoyé par le worker |
| `internal/notify` : regroupement des alertes, livraisons, envois avec reprises, préférences, boîte de réception | `src/lib/notify/*`, envoyé par le même worker |

## Pas encore porté

Ces parties du projet Go restent à faire, par ordre d'intérêt probable :

- rôles personnalisés (seuls owner, admin et member existent) ;
- export et effacement des données (RGPD) ;
- dépassement de quota facturé (le quota bloque, il ne facture pas encore) ;
- administration interne, flags, observabilité OpenTelemetry.

Les services Go utilisaient NATS, Temporal, Redis et ClickHouse. Cette version n'a besoin
que de Postgres. Les parties qui restent à porter pourront en réintroduire certains si
le volume l'exige.

## Organisation du code

```
migrations/            schéma SQL (RLS comprise)
scripts/migrate.mts    applique les migrations
scripts/worker.mts     le worker des vérifications
src/lib/               logique métier, sans dépendance à React
src/app/(auth)/        connexion, inscription, invitation, mot de passe
src/app/(app)/         tableau de bord : moniteurs, équipe, clés API
src/app/actions/       server actions des formulaires
src/app/v1/            API publique JSON
tests/                 tests unitaires et d'intégration (vitest)
```
