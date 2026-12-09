import { withTenant, isUniqueViolation, type Tx } from "../db";
import { record, changed } from "../audit/trail";
import { mayAddMember } from "../billing/entitlements";
import { ofSession } from "../audit/actor";
import { conflict, forbidden, invalid, notFound } from "../errors";
import { newId, newToken, isUuid } from "../ids";
import { covers, isRole, permissionsOf, type Role } from "../authz";
import { validEmail } from "./organizations";
import { send, baseUrl } from "./mail";
import type { Session } from "./auth";

const INVITE_TTL_MS = 7 * 24 * 3600 * 1000;

export interface Member {
  id: string;
  email: string;
  role: Role;
  userId: string | null;
  createdAt: Date;
}

export interface Invitation {
  id: string;
  email: string;
  role: Role;
  invitedBy: string;
  expiresAt: Date;
}

/**
 * Refuse de donner, changer ou retirer un rôle qui peut plus que l'appelant.
 * Sans ça, quiconque peut inviter pourrait inviter un propriétaire.
 */
function mayGive(who: Session, perms: readonly string[]) {
  if (!covers(who.permissions, perms)) throw forbidden("ce rôle peut plus que le vôtre");
}

function role(r: string): Role {
  if (!isRole(r)) throw invalid("le rôle doit être owner, admin ou member", "role");
  return r;
}

export function listMembers(who: Session): Promise<Member[]> {
  return withTenant(who.organizationId, (tx) => tx<Member[]>`
    SELECT id, email, role, user_id AS "userId", created_at AS "createdAt"
    FROM members ORDER BY created_at`);
}

export function listInvitations(who: Session): Promise<Invitation[]> {
  return withTenant(who.organizationId, (tx) => tx<Invitation[]>`
    SELECT i.id, i.email, i.role, u.email AS "invitedBy", i.expires_at AS "expiresAt"
    FROM invitations i JOIN users u ON u.id = i.invited_by
    WHERE i.expires_at > now() ORDER BY i.created_at`);
}

/** Enregistre une invitation, et envoie son lien par email. Le lien est aussi renvoyé. */
export async function inviteMember(who: Session, rawEmail: string, rawRole: string) {
  const email = validEmail(rawEmail);
  const r = role(rawRole);
  mayGive(who, permissionsOf(r));
  const { token, hash } = newToken();
  const expiresAt = new Date(Date.now() + INVITE_TTL_MS);
  const id = newId();
  try {
    await withTenant(who.organizationId, async (tx) => {
      const [m] = await tx`SELECT 1 FROM members WHERE email = ${email}`;
      if (m) throw conflict("cette adresse est déjà membre");
      // Inviter à nouveau la même adresse remplace l'ancien lien.
      await tx`DELETE FROM invitations WHERE email = ${email}`;
      await mayAddMember(tx, who.organizationId);
      await tx`INSERT INTO invitations (id, tenant_id, email, role, token_hash, invited_by, expires_at)
               VALUES (${id}, ${who.organizationId}, ${email}, ${r}, ${hash}, ${who.userId}, ${expiresAt})`;
      await record(tx, who.organizationId, ofSession(who), "member.invited", { kind: "invitation", id, name: email },
        changed("role", "", r));
    });
  } catch (err) {
    if (isUniqueViolation(err)) throw conflict("cette adresse a déjà une invitation");
    throw err;
  }
  const link = `${baseUrl()}/join?org=${who.organizationSlug}&token=${token}`;
  await send({ kind: "invite", to: email, link, organization: who.organizationName, invitedBy: who.email });
  return { id, email, role: r, expiresAt, link };
}

export async function revokeInvitation(who: Session, id: string) {
  if (!isUuid(id)) throw invalid("id doit être un UUID");
  await withTenant(who.organizationId, async (tx) => {
    const [inv] = await tx<{ email: string }[]>`DELETE FROM invitations WHERE id = ${id} RETURNING email`;
    if (!inv) throw notFound("pas d'invitation de ce nom");
    await record(tx, who.organizationId, ofSession(who), "invitation.revoked", { kind: "invitation", id, name: inv.email });
  });
}

async function memberFor(tx: Tx, id: string): Promise<Member> {
  if (!isUuid(id)) throw invalid("member_id doit être un UUID");
  const [m] = await tx<Member[]>`
    SELECT id, email, role, user_id AS "userId", created_at AS "createdAt"
    FROM members WHERE id = ${id} FOR UPDATE`;
  if (!m) throw notFound("pas de membre de ce nom");
  return m;
}

// Une organisation garde au moins un propriétaire. Le verrou sur les lignes des
// propriétaires empêche deux retraits simultanés de passer chacun de leur côté.
async function keepOneOwner(tx: Tx, leaving: Member) {
  if (leaving.role !== "owner") return;
  const owners = await tx`SELECT id FROM members WHERE role = 'owner' FOR UPDATE`;
  if (owners.length <= 1) throw conflict("une organisation garde au moins un propriétaire");
}

/** Donne un autre rôle à un membre. */
export function changeRole(who: Session, memberId: string, rawRole: string): Promise<Member> {
  const r = role(rawRole);
  return withTenant(who.organizationId, async (tx) => {
    const m = await memberFor(tx, memberId);
    // L'appelant doit couvrir le rôle actuel du membre, et celui qu'il recevrait.
    mayGive(who, [...permissionsOf(m.role), ...permissionsOf(r)]);
    if (r !== "owner") await keepOneOwner(tx, m);
    const [updated] = await tx<Member[]>`
      UPDATE members SET role = ${r} WHERE id = ${m.id}
      RETURNING id, email, role, user_id AS "userId", created_at AS "createdAt"`;
    if (m.role !== r) {
      await record(tx, who.organizationId, ofSession(who), "member.role_changed", { kind: "member", id: m.id, name: m.email },
        changed("role", m.role, r));
    }
    return updated;
  });
}

/** Retire quelqu'un de l'équipe, et ferme ses sessions dans l'organisation. */
export function removeMember(who: Session, memberId: string): Promise<void> {
  return withTenant(who.organizationId, async (tx) => {
    const m = await memberFor(tx, memberId);
    mayGive(who, permissionsOf(m.role));
    await keepOneOwner(tx, m);
    await tx`DELETE FROM members WHERE id = ${m.id}`;
    await record(tx, who.organizationId, ofSession(who), "member.removed", { kind: "member", id: m.id, name: m.email },
      changed("role", m.role, ""));
    if (m.userId) {
      await tx`DELETE FROM sessions WHERE user_id = ${m.userId} AND organization_id = ${who.organizationId}`;
    }
  });
}
