import { createHmac, timingSafeEqual } from "node:crypto";
import { sql, withTenant, withUser, isUniqueViolation } from "../db";
import { AppError, invalid, conflict } from "../errors";
import { newId, newToken, hashToken } from "../ids";
import { permissionsOf, type Role } from "../authz";
import { hashPassword, verifyPassword, needsRehash, validPassword, decoyHash } from "./password";
import { attempt, forgive } from "./throttle";
import { validOrganization, validEmail } from "./organizations";
import { send, baseUrl } from "./mail";
import * as twoFactor from "./two-factor";
import { passwordAllowed } from "./sso";
import { record, changed } from "../audit/trail";
import { person, type Origin } from "../audit/actor";

const SESSION_TTL_MS = 7 * 24 * 3600 * 1000; // une connexion dure une semaine
const VERIFY_TTL_MS = 24 * 3600 * 1000; // le lien de vérification, un jour
const RESET_TTL_MS = 3600 * 1000; // le lien de réinitialisation, une heure
const CHOICE_TTL_MS = 5 * 60 * 1000; // le temps de choisir une organisation
const PENDING_TTL_MS = 5 * 60 * 1000; // le temps de taper le code du second facteur

/** Une session ouverte, et ce qu'elle permet dans son organisation. */
export interface Session {
  userId: string;
  email: string;
  verified: boolean;
  organizationId: string;
  organizationName: string;
  organizationSlug: string;
  role: Role;
  permissions: readonly string[];
  expiresAt: Date;
  secondFactor: boolean; // la session a été ouverte avec un second facteur
  via: "password" | "sso"; // comment la session a été ouverte
  origin?: Origin; // d'où vient la requête en cours, pour le journal d'audit
}

/** La réponse unique à toute connexion qui échoue, quelle qu'en soit la raison. */
const badLogin = () => new AppError("unauthenticated", "email, mot de passe ou organisation incorrect");

interface UserRow {
  id: string;
  email: string;
  password_hash: string | null;
  verified_at: Date | null;
}

export async function startSession(
  userId: string, orgId: string, secondFactor = false, via: "password" | "sso" = "password", from: Origin = {},
): Promise<{ token: string; expiresAt: Date }> {
  const { token, hash } = newToken();
  const expiresAt = new Date(Date.now() + SESSION_TTL_MS);
  await withTenant(orgId, async (tx) => {
    await tx`INSERT INTO sessions (token_hash, user_id, organization_id, expires_at, second_factor, via)
             VALUES (${hash}, ${userId}, ${orgId}, ${expiresAt}, ${secondFactor}, ${via})`;
    const [u] = await tx<{ email: string }[]>`SELECT email FROM users WHERE id = ${userId}`;
    await record(tx, orgId, person(userId, u.email, from), "person.signed_in",
      { kind: "person", id: userId, name: u.email },
      changed("via", "", via), ...(secondFactor ? [changed("second_factor", "", true)] : []));
  });
  return { token, expiresAt };
}

/**
 * Ouvre la session, ou, pour une personne qui a la double authentification, met
 * la connexion de côté jusqu'à son code et renvoie le jeton qui la retrouve.
 */
async function finish(userId: string, orgId: string, from: Origin = {}): Promise<SessionOrPending> {
  const [u] = await sql<{ on: boolean }[]>`SELECT totp_enabled_at IS NOT NULL AS on FROM users WHERE id = ${userId}`;
  if (!u.on) return { kind: "session", ...(await startSession(userId, orgId, false, "password", from)) };
  const { token, hash } = newToken();
  await sql`INSERT INTO pending_logins (token_hash, user_id, organization_id, expires_at)
            VALUES (${hash}, ${userId}, ${orgId}, ${new Date(Date.now() + PENDING_TTL_MS)})`;
  return { kind: "pending", pendingToken: token };
}

export type SessionOrPending =
  | { kind: "session"; token: string; expiresAt: Date }
  | { kind: "pending"; pendingToken: string };

/** La seconde moitié d'une connexion : le jeton en attente, et le code qui en fait une session. */
export async function finishLogIn(pendingToken: string, code: string, clientAddress = "") {
  const [p] = await sql<{ user_id: string; organization_id: string; email: string }[]>`
    SELECT p.user_id, p.organization_id, u.email FROM pending_logins p JOIN users u ON u.id = p.user_id
    WHERE p.token_hash = ${hashToken(pendingToken)} AND p.expires_at > now()`;
  if (!p) throw new AppError("unauthenticated", "la connexion a expiré, recommencez");
  // Deviner un code compte comme deviner un mot de passe, sur les mêmes compteurs.
  const wait = await attempt(p.email, clientAddress);
  if (wait > 0) {
    throw new AppError("too_many", "trop de tentatives, réessayez plus tard", undefined, Math.ceil(wait / 1000));
  }
  await twoFactor.verify(p.user_id, code);
  const used = await sql`DELETE FROM pending_logins WHERE token_hash = ${hashToken(pendingToken)} RETURNING 1`;
  if (used.length === 0) throw new AppError("unauthenticated", "la connexion a expiré, recommencez");
  await forgive(p.email);
  return startSession(p.user_id, p.organization_id, true, "password", { address: clientAddress || undefined });
}

async function sendVerification(user: { id: string; email: string }) {
  const { token, hash } = newToken();
  await sql`INSERT INTO email_tokens (token_hash, user_id, purpose, expires_at)
            VALUES (${hash}, ${user.id}, 'verify', ${new Date(Date.now() + VERIFY_TTL_MS)})`;
  await send({ kind: "verify", to: user.email, link: `${baseUrl()}/verify-email?token=${token}` });
}

/** Crée un utilisateur et son organisation, envoie la vérification, et connecte. */
export async function signUp(input: {
  email: string;
  password: string;
  organizationName: string;
  organizationSlug: string;
  origin?: Origin;
}): Promise<{ token: string; expiresAt: Date }> {
  const email = validEmail(input.email);
  const bad = validPassword(input.password);
  if (bad) throw invalid(bad, "password");
  const { name, slug } = validOrganization(input.organizationName, input.organizationSlug);
  const passwordHash = await hashPassword(input.password);

  const userId = newId();
  const orgId = newId();
  try {
    await sql.begin(async (tx) => {
      await tx`INSERT INTO users (id, email, password_hash) VALUES (${userId}, ${email}, ${passwordHash})`;
      await tx`INSERT INTO organizations (id, name, slug) VALUES (${orgId}, ${name}, ${slug})`;
      await tx`SELECT set_config('app.tenant_id', ${orgId}, true)`;
      const memberId = newId();
      await tx`INSERT INTO members (id, tenant_id, user_id, email, role)
               VALUES (${memberId}, ${orgId}, ${userId}, ${email}, 'owner')`;
      const me = person(userId, email, input.origin);
      await record(tx, orgId, me, "organization.created", { kind: "organization", id: orgId, name },
        changed("slug", "", slug));
      await record(tx, orgId, me, "member.joined", { kind: "member", id: memberId, name: email }, changed("role", "", "owner"));
    });
  } catch (err) {
    if (isUniqueViolation(err, "users_email_key")) throw conflict("cette adresse a déjà un compte");
    if (isUniqueViolation(err, "organizations_slug_key")) throw conflict("ce slug est déjà pris");
    throw err;
  }
  await sendVerification({ id: userId, email });
  return startSession(userId, orgId, false, "password", input.origin);
}

export interface OrganizationChoice {
  name: string;
  slug: string;
}

export type LogInResult =
  | SessionOrPending
  | { kind: "choose"; choiceToken: string; choices: OrganizationChoice[] };

/** Les organisations d'une personne, par ordre d'arrivée. */
export async function myOrganizations(userId: string): Promise<(OrganizationChoice & { id: string })[]> {
  return withUser(userId, (tx) => tx<(OrganizationChoice & { id: string })[]>`
    SELECT o.id, o.name, o.slug FROM members m JOIN organizations o ON o.id = m.tenant_id
    WHERE m.user_id = ${userId} ORDER BY m.created_at`);
}

/**
 * Vérifie un email et un mot de passe, et ouvre une session dans une organisation.
 * Sans organisation nommée et avec plusieurs, renvoie la liste à choisir.
 */
export async function logIn(input: {
  email: string;
  password: string;
  organizationSlug?: string;
  clientAddress?: string;
}): Promise<LogInResult> {
  const email = input.email.trim().toLowerCase();
  // Rien de plus long qu'un vrai email ou un vrai mot de passe n'est compté ni hashé.
  if (email.length > 254 || input.password.length > 128) throw badLogin();

  const wait = await attempt(email, input.clientAddress ?? "");
  if (wait > 0) {
    throw new AppError("too_many", "trop de tentatives, réessayez plus tard", undefined, Math.ceil(wait / 1000));
  }

  const [user] = await sql<UserRow[]>`SELECT id, email, password_hash, verified_at FROM users
                                      WHERE lower(email) = ${email}`;
  // Pas d'utilisateur ? On vérifie quand même un mot de passe, pour que ça prenne autant de temps.
  const ok = await verifyPassword(user?.password_hash || (await decoyHash()), input.password);
  if (!user || !ok) throw badLogin();
  await forgive(email);
  if (user.password_hash && needsRehash(user.password_hash)) {
    const fresh = await hashPassword(input.password);
    await sql`UPDATE users SET password_hash = ${fresh} WHERE id = ${user.id}`;
  }

  const mine = await myOrganizations(user.id);
  let org = mine[0];
  if (input.organizationSlug) {
    org = mine.find((o) => o.slug === input.organizationSlug)!;
  } else if (mine.length > 1) {
    return {
      kind: "choose",
      choiceToken: signChoice(user.id),
      choices: mine.map(({ name, slug }) => ({ name, slug })),
    };
  }
  if (!org) throw badLogin(); // dans aucune organisation : autant dire pas de compte
  await passwordAllowed(user.id, org.id);
  return finish(user.id, org.id, { address: input.clientAddress || undefined });
}

// Le jeton de choix prouve qu'un mot de passe vient d'être vérifié, pendant cinq
// minutes. Il est signé, pas stocké.
function secret(): string {
  const s = process.env.SESSION_SECRET;
  if (!s && process.env.NODE_ENV === "production") throw new Error("SESSION_SECRET is not set");
  return s ?? "dev-only-secret-change-me";
}

function signChoice(userId: string): string {
  const body = `${userId}.${Date.now() + CHOICE_TTL_MS}`;
  const mac = createHmac("sha256", secret()).update(body).digest("base64url");
  return `${body}.${mac}`;
}

function readChoice(token: string): string | null {
  const [userId, exp, mac] = token.split(".");
  if (!userId || !exp || !mac) return null;
  const want = createHmac("sha256", secret()).update(`${userId}.${exp}`).digest();
  const got = Buffer.from(mac, "base64url");
  if (got.length !== want.length || !timingSafeEqual(got, want) || Date.now() > Number(exp)) return null;
  return userId;
}

/** Termine une connexion qui attendait le choix d'une organisation. */
export async function chooseOrganization(choiceToken: string, slug: string): Promise<SessionOrPending> {
  const userId = readChoice(choiceToken);
  if (!userId) throw new AppError("unauthenticated", "le choix a expiré, reconnectez-vous");
  const org = (await myOrganizations(userId)).find((o) => o.slug === slug);
  if (!org) throw badLogin();
  await passwordAllowed(userId, org.id);
  return finish(userId, org.id);
}

/** Passe une session ouverte dans une autre organisation de la même personne. */
export async function switchOrganization(token: string, slug: string) {
  const s = await lookupSession(token);
  if (!s) throw new AppError("unauthenticated", "session expirée");
  const org = (await myOrganizations(s.userId)).find((o) => o.slug === slug);
  if (!org) throw invalid("vous n'êtes pas membre de cette organisation");
  // Une organisation qui exige le SSO s'ouvre par son fournisseur, pas depuis une autre.
  await passwordAllowed(s.userId, org.id);
  await logOut(token);
  return startSession(s.userId, org.id, s.secondFactor, s.via, s.origin);
}

export async function logOut(token: string): Promise<void> {
  await sql`DELETE FROM sessions WHERE token_hash = ${hashToken(token)}`;
}

/** Dit à qui est une session, dans quelle organisation, et avec quel rôle. */
export async function lookupSession(token: string): Promise<Session | null> {
  const [s] = await sql<
    { user_id: string; email: string; verified_at: Date | null; organization_id: string; name: string;
      slug: string; expires_at: Date; second_factor: boolean; via: "password" | "sso" }[]
  >`SELECT s.user_id, u.email, u.verified_at, s.organization_id, o.name, o.slug, s.expires_at, s.second_factor, s.via
    FROM sessions s JOIN users u ON u.id = s.user_id JOIN organizations o ON o.id = s.organization_id
    WHERE s.token_hash = ${hashToken(token)} AND s.expires_at > now()`;
  if (!s) return null;
  const [m] = await withTenant(s.organization_id, (tx) =>
    tx<{ role: Role }[]>`SELECT role FROM members WHERE user_id = ${s.user_id}`,
  );
  if (!m) return null; // retiré de l'équipe : la session ne vaut plus rien
  return {
    userId: s.user_id,
    email: s.email,
    verified: s.verified_at !== null,
    organizationId: s.organization_id,
    organizationName: s.name,
    organizationSlug: s.slug,
    role: m.role,
    permissions: permissionsOf(m.role),
    expiresAt: s.expires_at,
    secondFactor: s.second_factor,
    via: s.via,
  };
}

async function consumeEmailToken(token: string, purpose: "verify" | "reset"): Promise<string | null> {
  const [row] = await sql<{ user_id: string }[]>`
    DELETE FROM email_tokens WHERE token_hash = ${hashToken(token)} AND purpose = ${purpose}
      AND expires_at > now()
    RETURNING user_id`;
  return row?.user_id ?? null;
}

/** Marque l'adresse comme vérifiée, avec le jeton du lien envoyé. */
export async function verifyEmail(token: string): Promise<void> {
  const userId = await consumeEmailToken(token, "verify");
  if (!userId) throw invalid("ce lien a expiré ou a déjà servi");
  await sql`UPDATE users SET verified_at = coalesce(verified_at, now()) WHERE id = ${userId}`;
}

/** Envoie un lien de réinitialisation. Répond pareil qu'il y ait un compte ou non. */
export async function requestPasswordReset(rawEmail: string): Promise<void> {
  const email = rawEmail.trim().toLowerCase();
  const [user] = await sql<{ id: string; email: string }[]>`SELECT id, email FROM users WHERE lower(email) = ${email}`;
  if (!user) return;
  const { token, hash } = newToken();
  await sql`INSERT INTO email_tokens (token_hash, user_id, purpose, expires_at)
            VALUES (${hash}, ${user.id}, 'reset', ${new Date(Date.now() + RESET_TTL_MS)})`;
  await send({ kind: "reset", to: user.email, link: `${baseUrl()}/reset-password?token=${token}` });
}

/** Change le mot de passe, et ferme toutes les sessions de la personne. */
export async function resetPassword(token: string, newPassword: string): Promise<void> {
  const bad = validPassword(newPassword);
  if (bad) throw invalid(bad, "password");
  const hash = await hashPassword(newPassword);
  const userId = await consumeEmailToken(token, "reset");
  if (!userId) throw invalid("ce lien a expiré ou a déjà servi");
  await sql.begin(async (tx) => {
    await tx`UPDATE users SET password_hash = ${hash}, verified_at = coalesce(verified_at, now()) WHERE id = ${userId}`;
    await tx`DELETE FROM sessions WHERE user_id = ${userId}`;
  });
}

/**
 * Fait de l'appelant un membre de l'organisation qui l'a invité. Avec une session,
 * il rejoint comme la personne qu'il est. Sans, il reçoit un compte pour l'adresse
 * invitée, et il est connecté.
 */
export async function acceptInvitation(input: {
  organizationSlug: string;
  token: string;
  userId?: string;
  password?: string;
}): Promise<{ token: string; expiresAt: Date } | null> {
  const [org] = await sql<{ id: string }[]>`SELECT id FROM organizations WHERE slug = ${input.organizationSlug}`;
  const badLink = invalid("ce lien d'invitation a expiré ou a déjà servi");
  if (!org) throw badLink;

  let passwordHash: string | undefined;
  if (!input.userId) {
    const bad = validPassword(input.password ?? "");
    if (bad) throw invalid(bad, "password");
    passwordHash = await hashPassword(input.password!);
  }

  let userId = input.userId;
  try {
    await withTenant(org.id, async (tx) => {
      const [inv] = await tx<{ email: string; role: Role }[]>`
        DELETE FROM invitations WHERE token_hash = ${hashToken(input.token)} AND expires_at > now()
        RETURNING email, role`;
      if (!inv) throw badLink;
      if (userId) {
        const [u] = await tx<{ email: string }[]>`SELECT email FROM users WHERE id = ${userId}`;
        if (!u || u.email.toLowerCase() !== inv.email.toLowerCase()) {
          throw invalid("cette invitation a été envoyée à une autre adresse");
        }
      } else {
        // Ils ont cliqué sur un lien envoyé à cette adresse : elle est à eux.
        userId = newId();
        await tx`INSERT INTO users (id, email, password_hash, verified_at)
                 VALUES (${userId}, ${inv.email}, ${passwordHash!}, now())`;
      }
      const memberId = newId();
      await tx`INSERT INTO members (id, tenant_id, user_id, email, role)
               VALUES (${memberId}, ${org.id}, ${userId!}, ${inv.email}, ${inv.role})`;
      await record(tx, org.id, person(userId!, inv.email), "member.joined", { kind: "member", id: memberId, name: inv.email },
        changed("role", "", inv.role), changed("via", "", "invitation"));
    });
  } catch (err) {
    if (isUniqueViolation(err, "users_email_key")) {
      throw conflict("cette adresse a déjà un compte : connectez-vous, puis acceptez l'invitation");
    }
    if (isUniqueViolation(err, "members_tenant_id_email_key")) throw conflict("vous êtes déjà membre");
    throw err;
  }
  if (input.userId) return null;
  return startSession(userId!, org.id);
}
