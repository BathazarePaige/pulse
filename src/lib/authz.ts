// Ce qu'un appelant peut faire : les permissions connues, et les rôles intégrés.
// Reprend internal/platform/authz, limité aux permissions du cœur produit.

export const MembersRead = "members:read";
export const MembersInvite = "members:invite";
export const MembersRemove = "members:remove";
export const RolesManage = "roles:manage";
export const MonitorsRead = "monitors:read";
export const MonitorsWrite = "monitors:write";
export const APIKeysManage = "api_keys:manage";
export const AuditRead = "audit:read";
export const WebhooksManage = "webhooks:manage";
// Réservée aux propriétaires : renommer l'organisation. Elle tient aussi la place des
// permissions de facturation du projet Go, pour qu'un admin ne puisse pas nommer un owner.
export const OrganizationManage = "organization:manage";

export const ALL = [
  MembersRead, MembersInvite, MembersRemove, RolesManage, MonitorsRead, MonitorsWrite, APIKeysManage, AuditRead, WebhooksManage,
  OrganizationManage,
] as const;

/** Les permissions qu'une clé API peut porter. */
export const KEY_SCOPES = [MonitorsRead, MonitorsWrite, AuditRead] as const;

export const ROLES = ["owner", "admin", "member"] as const;
export type Role = (typeof ROLES)[number];

const BUILT_IN: Record<Role, readonly string[]> = {
  owner: ALL,
  admin: ALL.filter((p) => p !== OrganizationManage),
  member: [MembersRead, MonitorsRead, MonitorsWrite],
};

export const isRole = (r: string): r is Role => (ROLES as readonly string[]).includes(r);
export const permissionsOf = (role: Role): readonly string[] => BUILT_IN[role];

/** Vrai si have contient toutes les permissions de want. */
export const covers = (have: readonly string[], want: readonly string[]) =>
  want.every((p) => have.includes(p));
