# Feuille de route : finir le portage de Pulse en Next.js

Ce document décrit ce qui reste à porter du projet Go ([dev-marker/pulse](https://github.com/dev-marker/pulse))
vers cette application Next.js, dans quel ordre et pour quel effort.

Les estimations sont en **jours de travail d'une personne** sur le code, tests compris.
Ce sont des ordres de grandeur, établis à partir de la taille du code Go correspondant.

## Où on en est

| Étape | État |
|---|---|
| Cœur : comptes, organisations, équipe, clés API, moniteurs, sonde HTTP, worker, API `/v1/monitors`, tableau de bord | ✅ fait |
| Alertes quand un site tombe ou revient : confirmation, regroupement, email + Pulse, reprises, préférences | ✅ fait |
| 1. Postgres en production : partitions par jour, ménage, pooling, rôles vérifiés, Docker, sauvegardes, CI | ✅ fait · Postgres auto-hébergé, voir [DEPLOY.md](DEPLOY.md) |
| 2. Double authentification : TOTP, QR code, codes de secours, connexion en deux temps, secret chiffré | ✅ fait |
| 3. SSO par organisation : OIDC + PKCE, première connexion, domaines, SSO obligatoire, garde anti-SSRF | ✅ fait |
| 4. Journal d'audit : même transaction, chaîne de hash, points de contrôle signés, API, export vérifiable | ✅ fait |
| 5. Facturation : Stripe Billing (Checkout, portail, webhooks, suspension) + Mobile Money par Tara | ✅ fait (code) · comptes Stripe et Tara à brancher |
| 6. Droits par plan, usage, quota mensuel, limites de débit de l'API, exceptions à la main | ✅ fait · dépassement facturé reporté |
| 7. Webhooks sortants signés, emails de facturation et de quota, rappels Mobile Money, rapport hebdomadaire | ✅ fait · email de bienvenue et SSE laissés de côté |
| 8. Agrégats horaires (p50/p95), graphiques 24 h / 7 j / 30 j, API de rapports, chiffres internes (MRR, churn, essais) | ✅ fait · ClickHouse inutile à ce volume |

## L'ordre proposé

```
1. Postgres en production ──┬── 2. Double authentification ── 3. SSO par organisation
                            ├── 4. Journal d'audit
                            └── 5. Facturation ── 6. Droits par plan et quotas ── 8. Analytics
                                                          │
                            7. Notifications (suite) ◄────┘
```

Le journal d'audit passe **avant** la facturation et les quotas : ces étapes écrivent
dans le journal, et l'avoir prêt évite de revenir sur chacune ensuite.

Total : **environ 45 à 60 jours**, soit 9 à 12 semaines pour une personne seule.

---

## 1. Postgres en production · 2 à 3 jours · ✅ fait

**Pourquoi d'abord :** tout le reste en dépend. Aujourd'hui la base tourne en local.

- Choisir l'hébergement : Neon, Supabase ou RDS. Tous gèrent la Row-Level Security.
- Créer les rôles `pulse_owner` (migrations) et `pulse_app` (application et worker).
  Vérifier que `pulse_app` n'est ni propriétaire ni `BYPASSRLS`.
- Lancer `npm run migrate` dans le pipeline de déploiement, avant le démarrage de l'app.
- Pooling : avec PgBouncer en mode transaction, passer `prepare: false` à `postgres()`.
  Nos `set_config(..., true)` sont locaux à la transaction, donc compatibles.
- Rétention : `check_results` grossit vite. Partitionner par jour (comme l'épisode 28
  du projet Go) et supprimer au-delà de 7 jours. Purger aussi les sessions, jetons
  d'email, tentatives de connexion et clés d'idempotence expirés.
- Sauvegardes et un essai de restauration, à refaire chaque mois.
- Déployer le worker comme un processus à part (un service Railway, Fly ou un conteneur).

**Fini quand :** l'app et le worker tournent sur la base hébergée, et une restauration a été testée.

## 2. Double authentification (TOTP) · 3 jours · ✅ fait

**Dépend de :** 1.

- Inscription d'une application d'authentification : secret, QR code, confirmation par un code.
- Dix codes de secours, stockés hashés, à usage unique.
- Connexion en deux temps : le mot de passe donne un jeton « en attente », le code
  ouvre la session (`FinishLogIn` dans le projet Go).
- Le secret TOTP chiffré en base (clé dans une variable d'environnement), pas en clair.
- La session retient si un second facteur a été vérifié.

## 3. SSO par organisation (OIDC) · 5 jours · ✅ fait

**Dépend de :** 2 (même flux de connexion en deux temps).

- Une connexion OIDC par organisation : Google Workspace, Microsoft Entra, Okta…
  Issuer, client ID et secret (chiffré), domaines autorisés.
- Flux `StartSSO` / `FinishSSO` avec `state` et PKCE ; validation de l'ID token.
- Création du compte à la première connexion, rôle `member` par défaut.
- Option « SSO obligatoire » : plus de mot de passe ni d'invitation par mot de passe
  dans cette organisation. Une session par mot de passe ne peut pas y entrer.
- La découverte de l'issuer passe par la garde anti-SSRF déjà écrite pour la sonde.
- Plus tard (étape 6) : réserver le SSO aux plans qui l'incluent.

## 4. Journal d'audit · 4 jours · ✅ fait

**Dépend de :** 1.

- Une table `audit_entries` par organisation : qui, quoi, sur quoi, quand, depuis où.
- Écrite **dans la même transaction** que l'action (comme les alertes) : pas d'action
  sans trace, pas de trace sans action.
- Chaîne de hash par organisation : chaque entrée contient le hash de la précédente,
  ce qui rend toute modification visible. Points de contrôle signés chaque jour.
- Brancher les actions existantes : connexion, membres, rôles, clés API, moniteurs.
- API `/v1/audit/entries` (pagination par curseur) et export JSON vérifiable hors ligne.
- Page « Journal » dans le tableau de bord, réservée à `audit:read`.

## 5. Facturation · 10 à 12 jours · ✅ fait

**Dépend de :** 1, et 4 pour tracer les changements de plan.

Le projet Go fait tout lui-même : catalogue, abonnements, essais, prorata, factures à
numéros sans trou, relances, avec Temporal pour les workflows (près de 3 000 lignes).
**Choix retenu : Stripe Billing, plus le Mobile Money** pour les clients qui paient
sans carte (Afrique de l'Ouest et centrale). Stripe Billing à la place : il gère les essais, le
prorata, les factures, les relances et le portail client. C'est 2 à 3 fois moins de code.

- Catalogue : Free, Pro, Business, en centimes, avec les produits et prix Stripe.
- Stripe Checkout pour souscrire, Customer Portal pour changer de carte ou de plan.
- Webhook Stripe signé, traité une seule fois par événement : il met à jour l'abonnement local.
- Essai de 14 jours.
- Impayé : emails de relance (étape 7), puis suspension. Une organisation suspendue a
  ses moniteurs retirés du planning, et les retrouve au paiement (`standings` en Go).
- Page « Facturation » : plan, prochaine facture, historique.
- **Mobile Money** (fait avec Tara) : Stripe ne prélève pas le Mobile Money en abonnement.
  Pulse émet donc lui-même une facture de 1 à 12 mois en FCFA, payée par un lien Tara ;
  le paiement, reconfirmé auprès de Tara, prolonge le plan. Les rappels avant échéance
  viennent avec l'étape 7.

**Si tu préfères garder la logique maison du projet Go**, compter plutôt 20 à 25 jours,
avec un équivalent de Temporal (Inngest, Trigger.dev ou des tâches Postgres).

## 6. Droits par plan, mesure d'usage et quotas · 6 à 7 jours · ✅ fait

**Dépend de :** 5.

- Droits par plan : nombre de moniteurs, intervalle minimum, membres, SSO, rétention.
  Vérifiés côté serveur à chaque création ou modification (le Go renvoie `402` avec
  `entitlement` et `upgrade` dans le problem+json : à reprendre tel quel).
- Mesure d'usage : chaque vérification compte, une seule fois. Des compteurs par heure
  dans Postgres suffisent largement au début ; ClickHouse seulement si le volume l'exige.
- Quotas par période : limite douce (alerte à 80 % et 100 %) et limite dure (on saute
  les vérifications, marquées `skipped`). Le Go les tient dans Redis ; Postgres suffit
  tant qu'on reste sous quelques centaines de vérifications par seconde.
- Dépassement facturé sur la facture suivante (usage reporté à Stripe). **Reporté** : le
  quota bloque au-delà de 110 % mais ne facture pas. Pour un vrai paiement à l'usage, la
  voie que Stripe recommande aujourd'hui est Metronome ; à décider quand le besoin existe.
- Limites de débit de l'API publique (en-têtes `RateLimit`, `429` avec `Retry-After`).
- Exceptions par organisation, posées à la main.

## 7. Notifications (suite) · 5 à 6 jours · ✅ fait

**Dépend de :** 5 et 6 pour les emails qui les concernent. Les webhooks peuvent commencer avant.

Les alertes de panne sont faites. Il reste :

- **Webhooks sortants** (3 jours) : endpoints par organisation, signés selon Standard
  Webhooks, reprises, journal des livraisons, renvoi manuel, désactivation automatique
  après des échecs répétés, rotation du secret. Ils réutilisent le système de livraisons
  déjà en place.
- **Emails de facturation et de quotas** (1 jour) : paiement échoué, compte suspendu ou
  rétabli, quota atteint. Les sujets `billing` (obligatoire) et `usage` existent en Go.
- **Rapport hebdomadaire** (1 jour) : disponibilité de la semaine par moniteur.
- **Email de bienvenue** et boîte de réception vraiment en direct (SSE au lieu du
  rafraîchissement toutes les 15 s) : optionnels.

## 8. Analytics et rapports · 5 à 7 jours · ✅ fait

**Dépend de :** 1 (rétention) et 6 (mesure d'usage).

- Agrégats par heure et par jour des vérifications : disponibilité, nombre, p50 et p95
  du temps de réponse. Calculés en continu dans Postgres, pour garder l'historique après
  la purge des vérifications brutes.
- API `/v1/monitors/{id}/report` et `/v1/report` (paramètres `from`, `to`, `bucket`).
- Graphiques dans le tableau de bord : disponibilité et temps de réponse sur 24 h,
  7 et 30 jours.
- Côté interne (épisode 29 du Go) : MRR, churn, conversion des essais, pour l'équipe Pulse.
- ClickHouse seulement si les agrégats Postgres deviennent lents.

---

## Ce qui reste hors de cette feuille de route

Rôles personnalisés, administration interne (support, crédits), départ et export des
données d'une organisation, effacement RGPD, chiffrement par organisation, feature flags,
OpenTelemetry. Utiles, mais ils viennent après un produit qui facture.
