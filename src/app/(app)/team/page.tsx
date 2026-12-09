import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { listMembers, listInvitations } from "@/lib/identity/members";
import { MembersRead, MembersInvite, MembersRemove, RolesManage } from "@/lib/authz";
import { ago } from "@/components/status";
import { InviteForm, RoleForm, RemoveButton, RevokeInvitationButton } from "./forms";

const LABEL: Record<string, string> = { owner: "Propriétaire", admin: "Admin", member: "Membre" };

export default async function TeamPage() {
  const s = await requireSession();
  if (!s.permissions.includes(MembersRead)) redirect("/monitors");
  const [members, invitations] = await Promise.all([listMembers(s), listInvitations(s)]);
  const can = (p: string) => s.permissions.includes(p);

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-semibold">Équipe</h1>

      {can(MembersInvite) && (
        <section className="card">
          <h2 className="mb-3 font-semibold">Inviter quelqu&apos;un</h2>
          <InviteForm />
        </section>
      )}

      <section className="card overflow-x-auto">
        <h2 className="mb-3 font-semibold">Membres</h2>
        <table className="table">
          <thead><tr><th>Email</th><th>Rôle</th><th>Depuis</th><th /></tr></thead>
          <tbody>
            {members.map((m) => (
              <tr key={m.id}>
                <td>{m.email}{m.userId === s.userId && <span className="ml-2 text-xs text-muted">(vous)</span>}</td>
                <td>{can(RolesManage) ? <RoleForm memberId={m.id} role={m.role} /> : LABEL[m.role]}</td>
                <td className="text-muted">{ago(m.createdAt)}</td>
                <td>{can(MembersRemove) && <RemoveButton memberId={m.id} />}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      {invitations.length > 0 && (
        <section className="card overflow-x-auto">
          <h2 className="mb-3 font-semibold">Invitations en attente</h2>
          <table className="table">
            <thead><tr><th>Email</th><th>Rôle</th><th>Invité par</th><th>Expire</th><th /></tr></thead>
            <tbody>
              {invitations.map((i) => (
                <tr key={i.id}>
                  <td>{i.email}</td>
                  <td>{LABEL[i.role]}</td>
                  <td className="text-muted">{i.invitedBy}</td>
                  <td className="text-muted">{ago(i.expiresAt)}</td>
                  <td>{can(MembersInvite) && <RevokeInvitationButton id={i.id} />}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </div>
  );
}
