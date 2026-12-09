import * as oidc from "openid-client";
import { sql, withTenant, isUniqueViolation, type Tx } from "../db";
import { AppError, conflict, forbidden, invalid, notFound } from "../errors";
import { newId, newToken, hashToken } from "../ids";
import { seal, open } from "../crypt";
import { guardedFetch } from "../guarded-fetch";
import { OrganizationManage, type Role } from "../authz";
import { baseUrl } from "./mail";
import { startSession } from "./auth";
import type { Session } from "./auth";
import { record, changed } from "../audit/trail";
import { mayAddMember, mayUseSSO } from "../billing/entitlements";
import { ofSession, person, type Origin } from "../audit/actor";

// Connexion par le fournisseur d'identité d'une organisation (OpenID Connect) :
// Google Workspace, Microsoft Entra, Okta… Port de internal/identity/sso.go.

const STATE_TTL_MS = 10 * 60 * 1000; // le temps de se connecter chez le fournisseur
const METADATA_TTL_MS = 3600 * 1000; // ce que publie un fournisseur, gardé une heure

export const callbackUrl = () => `${baseUrl()}/sso/callback`;

/** Une connexion SSO, telle qu'on la montre : jamais le secret. */
export interface SSOConnection {
  issuer: string;
  clientId: string;
  defaultRole: Extract<Role, "member" | "admin">;
  allowedDomains: string[];
  enforced: boolean;
}

interface Row {
  issuer: string;
  client_id: string;
  client_secret_sealed: Buffer;
  default_role: SSOConnection["defaultRole"];
  allowed_domains: string[];
  enforced: boolean;
}

const present = (r: Row): SSOConnection => ({
  issuer: r.issuer, clientId: r.client_id, defaultRole: r.default_role,
  allowedDomains: r.allowed_domains, enforced: r.enforced,
});

async function rowOf(tx: Tx): Promise<Row | undefined> {
  const [r] = await tx<Row[]>`SELECT issuer, client_id, client_secret_sealed, default_role, allowed_domains, enforced
                             FROM sso_connections`;
  return r;
}

// --- Les fournisseurs -------------------------------------------------------

/** En local seulement (ALLOW_PRIVATE_TARGETS=1), un issuer peut être en http. */
const localDev = () => process.env.ALLOW_PRIVATE_TARGETS === "1";

const known = new Map<string, { metadata: oidc.ServerMetadata; at: number }>();

/**
 * Ce qu'un fournisseur publie sur lui-même (ses adresses, ses clés). L'issuer est une
 * adresse tapée par un client : on n'y va qu'à travers la garde anti-SSRF.
 */
async function configFor(issuer: string, clientId: string, clientSecret: string): Promise<oidc.Configuration> {
  const insecure = new URL(issuer).protocol === "http:";
  let found = known.get(issuer);
  if (!found || Date.now() - found.at > METADATA_TTL_MS) {
    const c = await oidc.discovery(new URL(issuer), clientId, undefined, undefined, {
      [oidc.customFetch]: guardedFetch,
      execute: insecure ? [oidc.allowInsecureRequests] : [],
      timeout: 5,
    });
    found = { metadata: c.serverMetadata(), at: Date.now() };
    known.set(issuer, found);
  }
  const config = new oidc.Configuration(found.metadata, clientId, clientSecret);
  config[oidc.customFetch] = guardedFetch;
  config.timeout = 5;
  if (insecure) oidc.allowInsecureRequests(config);
  return config;
}

// --- Réglages de l'organisation ----------------------------------------------

export async function getConnection(s: Session): Promise<SSOConnection | null> {
  const r = await withTenant(s.organizationId, rowOf);
  return r ? present(r) : null;
}

function mustManage(s: Session) {
  if (!s.permissions.includes(OrganizationManage)) throw forbidden("seul un owner règle le SSO");
}

function validIssuer(raw: string): string {
  let u: URL;
  try {
    u = new URL(raw.trim());
  } catch {
    throw invalid("l'issuer doit être une adresse https", "issuer");
  }
  if (u.protocol !== "https:" && !(localDev() && u.protocol === "http:")) {
    throw invalid("l'issuer doit être une adresse https", "issuer");
  }
  return u.href.replace(/\/$/, "");
}

function validDomains(raw: string): string[] {
  const list = raw.split(/[\s,;]+/).map((d) => d.trim().toLowerCase().replace(/^@/, "")).filter(Boolean);
  for (const d of list) {
    if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(d)) throw invalid(`« ${d} » n'est pas un domaine`, "allowed_domains");
  }
  return [...new Set(list)];
}

/**
 * Enregistre la connexion de l'organisation, à la place de celle qu'elle avait.
 * Rendre le SSO obligatoire ferme les sessions par mot de passe, sauf celles des owners.
 */
export async function setConnection(s: Session, input: {
  issuer: string;
  clientId: string;
  clientSecret: string; // vide : garder celui qu'on a
  defaultRole: string;
  allowedDomains: string;
  enforced: boolean;
}): Promise<SSOConnection> {
  mustManage(s);
  const issuer = validIssuer(input.issuer);
  const clientId = input.clientId.trim();
  if (!clientId) throw invalid("le client ID est obligatoire", "client_id");
  if (input.defaultRole !== "member" && input.defaultRole !== "admin") throw invalid("rôle inconnu", "default_role");
  const allowedDomains = validDomains(input.allowedDomains);

  const before = await withTenant(s.organizationId, rowOf);
  // Seule une nouvelle connexion demande le plan : une connexion en place continue de
  // marcher après un passage à un plan plus petit, ses membres n'ont peut-être pas de mot de passe.
  if (!before) await withTenant(s.organizationId, (tx) => mayUseSSO(tx, s.organizationId));
  const clientSecret = input.clientSecret.trim() || (before ? open(before.client_secret_sealed, s.organizationId) : "");
  if (!clientSecret) throw invalid("le client secret est obligatoire", "client_secret");

  // Une requête au fournisseur maintenant : une faute de frappe se voit aujourd'hui,
  // par la personne qui l'a faite, et pas à la première connexion de quelqu'un.
  try {
    known.delete(issuer);
    await configFor(issuer, clientId, clientSecret);
  } catch (err) {
    console.warn("[sso] découverte refusée", issuer, err);
    throw invalid("aucun fournisseur OpenID Connect ne répond à cet issuer", "issuer");
  }

  const row = {
    tenant_id: s.organizationId, issuer, client_id: clientId,
    client_secret_sealed: seal(clientSecret, s.organizationId),
    default_role: input.defaultRole, allowed_domains: allowedDomains, enforced: input.enforced,
  };
  await withTenant(s.organizationId, async (tx) => {
    await tx`INSERT INTO sso_connections ${tx(row)}
             ON CONFLICT (tenant_id) DO UPDATE SET issuer = excluded.issuer, client_id = excluded.client_id,
               client_secret_sealed = excluded.client_secret_sealed, default_role = excluded.default_role,
               allowed_domains = excluded.allowed_domains, enforced = excluded.enforced, updated_at = now()`;
    await record(tx, s.organizationId, ofSession(s), "sso.configured", { kind: "sso_connection", id: s.organizationId, name: issuer },
      changed("issuer", before?.issuer, issuer), changed("client_id", before?.client_id, clientId),
      changed("default_role", before?.default_role, input.defaultRole),
      changed("allowed_domains", before?.allowed_domains.join(" "), allowedDomains.join(" ")),
      changed("enforced", before?.enforced, input.enforced));
    if (input.enforced) {
      await tx`DELETE FROM sessions WHERE organization_id = ${s.organizationId} AND via = 'password'
               AND user_id NOT IN (SELECT user_id FROM members WHERE role = 'owner' AND user_id IS NOT NULL)`;
    }
  });
  return present({ ...row, default_role: row.default_role as SSOConnection["defaultRole"] });
}

/** Supprime la connexion : les mots de passe marchent à nouveau. */
export async function removeConnection(s: Session): Promise<void> {
  mustManage(s);
  await withTenant(s.organizationId, async (tx) => {
    const [gone] = await tx<{ issuer: string }[]>`DELETE FROM sso_connections RETURNING issuer`;
    if (!gone) throw notFound("cette organisation n'a pas de SSO");
    await record(tx, s.organizationId, ofSession(s), "sso.removed", { kind: "sso_connection", id: s.organizationId, name: gone.issuer });
  });
}

/**
 * Refuse le mot de passe dans une organisation qui exige le SSO, sauf à un owner :
 * un fournisseur en panne ne doit pas enfermer toute une organisation dehors.
 */
export async function passwordAllowed(userId: string, orgId: string): Promise<void> {
  const [r] = await withTenant(orgId, (tx) => tx<{ enforced: boolean; role: Role | null }[]>`
    SELECT c.enforced, (SELECT role FROM members WHERE user_id = ${userId}) AS role FROM sso_connections c`);
  if (r?.enforced && r.role !== "owner") {
    throw new AppError("forbidden", "cette organisation se connecte par son fournisseur d'identité (SSO)");
  }
}

// --- La connexion -------------------------------------------------------------

/**
 * Ce qu'une connexion SSO peut dire en échouant. La page de connexion reçoit la clé
 * dans l'adresse, jamais le texte : personne ne fait afficher ce qu'il veut par un lien.
 */
export const SSO_ERRORS = {
  no_sso: "cette organisation n'a pas de SSO",
  down: "le fournisseur d'identité ne répond pas",
  refused: "le fournisseur d'identité n'a pas confirmé la connexion",
  expired: "la connexion a expiré, recommencez",
  domain: "votre adresse n'a pas un domaine accepté par cette organisation",
  exists: "cette adresse a déjà un compte Pulse : demandez une invitation à l'organisation",
  full: "l'organisation a atteint le nombre de membres de son plan : prévenez un owner",
} as const;
export type SSOErrorKey = keyof typeof SSO_ERRORS;

/** La clé d'une erreur SSO, pour l'adresse de retour. */
export function ssoErrorKey(err: AppError): SSOErrorKey {
  const found = Object.entries(SSO_ERRORS).find(([, m]) => m === err.message);
  return (found?.[0] as SSOErrorKey) ?? "refused";
}

const noSSO = () => notFound(SSO_ERRORS.no_sso);
const providerDown = () => new AppError("unavailable", SSO_ERRORS.down);
const notBelieved = () => new AppError("unauthenticated", SSO_ERRORS.refused);

async function connectionOfSlug(slug: string): Promise<{ orgId: string; row: Row }> {
  const [org] = await sql<{ id: string }[]>`SELECT id FROM organizations WHERE slug = ${slug.trim().toLowerCase()}`;
  // Une organisation inconnue et une organisation sans SSO se ressemblent, pour un inconnu.
  if (!org) throw noSSO();
  const row = await withTenant(org.id, rowOf);
  if (!row) throw noSSO();
  return { orgId: org.id, row };
}

/** Commence une connexion chez le fournisseur de l'organisation : l'adresse où envoyer le navigateur. */
export async function startSSO(slug: string): Promise<string> {
  const { orgId, row } = await connectionOfSlug(slug);
  let config: oidc.Configuration;
  try {
    config = await configFor(row.issuer, row.client_id, open(row.client_secret_sealed, orgId));
  } catch (err) {
    console.warn("[sso] fournisseur injoignable", row.issuer, err);
    throw providerDown();
  }
  const { token: state, hash } = newToken();
  const nonce = oidc.randomNonce();
  const verifier = oidc.randomPKCECodeVerifier();
  await sql`INSERT INTO sso_states (state_hash, organization_id, nonce, verifier, expires_at)
            VALUES (${hash}, ${orgId}, ${nonce}, ${verifier}, ${new Date(Date.now() + STATE_TTL_MS)})`;
  return oidc.buildAuthorizationUrl(config, {
    redirect_uri: callbackUrl(),
    scope: "openid email profile",
    state,
    nonce,
    code_challenge: await oidc.calculatePKCECodeChallenge(verifier),
    code_challenge_method: "S256",
  }).href;
}

/**
 * Le retour du navigateur : on échange le code contre un ID token, serveur à serveur,
 * avec notre secret et le verifier PKCE. Ouvre une session dans l'organisation.
 */
export async function finishSSO(query: URLSearchParams, from: Origin = {}): Promise<{ token: string; expiresAt: Date }> {
  const state = query.get("state") ?? "";
  // On prend l'état et on l'efface : quoi qu'il arrive ensuite, il a servi.
  const [waiting] = await sql<{ organization_id: string; nonce: string; verifier: string }[]>`
    DELETE FROM sso_states WHERE state_hash = ${hashToken(state)} AND expires_at > now()
    RETURNING organization_id, nonce, verifier`;
  if (!waiting) throw new AppError("unauthenticated", SSO_ERRORS.expired);
  const orgId = waiting.organization_id;
  const row = await withTenant(orgId, rowOf);
  if (!row) throw noSSO();

  let config: oidc.Configuration;
  try {
    config = await configFor(row.issuer, row.client_id, open(row.client_secret_sealed, orgId));
  } catch (err) {
    console.warn("[sso] fournisseur injoignable", row.issuer, err);
    throw providerDown();
  }
  let claims: oidc.IDToken;
  try {
    // Vérifie la signature avec les clés du fournisseur, puis l'issuer, l'audience,
    // l'expiration, le nonce et l'état. Rien du jeton n'est lu avant.
    const tokens = await oidc.authorizationCodeGrant(config, new URL(`${callbackUrl()}?${query}`), {
      pkceCodeVerifier: waiting.verifier,
      expectedNonce: waiting.nonce,
      expectedState: state,
      idTokenExpected: true,
    });
    claims = tokens.claims()!;
  } catch (err) {
    console.warn("[sso] réponse refusée", row.issuer, err);
    throw notBelieved();
  }
  const email = typeof claims.email === "string" ? claims.email.trim().toLowerCase() : "";
  if (!email || claims.email_verified !== true) {
    console.warn("[sso] pas d'email vérifié", row.issuer, claims.sub);
    throw notBelieved();
  }
  const domain = email.split("@")[1];
  if (row.allowed_domains.length > 0 && !row.allowed_domains.includes(domain)) {
    throw forbidden(SSO_ERRORS.domain);
  }
  const userId = await ssoLogin(orgId, row, claims.sub, email);
  return startSession(userId, orgId, false, "sso", from);
}

/**
 * La personne qu'est un subject chez le fournisseur. La première fois, il est lié au
 * membre qui a cet email, ou à un nouveau compte. Et qui le fournisseur laisse entrer
 * devient membre, avec le rôle par défaut. Tout dans une transaction.
 */
export async function ssoLogin(orgId: string, row: Pick<Row, "issuer" | "default_role">, subject: string, email: string): Promise<string> {
  try {
    return await withTenant(orgId, async (tx) => {
      const [known] = await tx<{ user_id: string }[]>`
        SELECT user_id FROM sso_identities WHERE issuer = ${row.issuer} AND subject = ${subject}`;
      let userId = known?.user_id;
      if (!userId) {
        // Un nouveau subject. Quelqu'un de l'équipe, avec cette adresse ?
        const [member] = await tx<{ user_id: string }[]>`
          SELECT user_id FROM members WHERE lower(email) = ${email} AND user_id IS NOT NULL`;
        userId = member?.user_id;
        if (!userId) {
          // Sinon un nouveau compte. Une adresse qui a déjà un compte Pulse ailleurs n'est
          // pas reprise : le fournisseur d'une organisation ne parle pas pour les autres.
          userId = newId();
          await tx`INSERT INTO users (id, email, password_hash, verified_at) VALUES (${userId}, ${email}, NULL, now())`;
        }
        await tx`INSERT INTO sso_identities (tenant_id, issuer, subject, user_id)
                 VALUES (${orgId}, ${row.issuer}, ${subject}, ${userId})`;
      }
      const [isMember] = await tx`SELECT 1 FROM members WHERE user_id = ${userId}`;
      if (!isMember) {
        await mayAddMember(tx, orgId).catch(() => { throw forbidden(SSO_ERRORS.full); });
        const [m] = await tx<{ id: string }[]>`INSERT INTO members (id, tenant_id, user_id, email, role)
                 VALUES (${newId()}, ${orgId}, ${userId}, ${email}, ${row.default_role})
                 ON CONFLICT (tenant_id, email) DO UPDATE SET user_id = excluded.user_id RETURNING id`;
        await record(tx, orgId, person(userId, email), "member.joined", { kind: "member", id: m.id, name: email },
          changed("role", "", row.default_role), changed("via", "", "sso"));
      }
      return userId;
    });
  } catch (err) {
    if (isUniqueViolation(err)) {
      throw conflict(SSO_ERRORS.exists);
    }
    throw err;
  }
}
