"use client";

import { useActionState } from "react";
import { inviteAction, changeRoleAction, removeMemberAction, revokeInvitationAction } from "@/app/actions/team";
import { Field, Message, Submit } from "@/components/form";

const ROLES = [
  ["owner", "Propriétaire"],
  ["admin", "Admin"],
  ["member", "Membre"],
] as const;

export function InviteForm() {
  const [state, action] = useActionState(inviteAction, {});
  const link = state.data?.link as string | undefined;
  return (
    <form action={action} className="space-y-3">
      <Message state={state} />
      {link && (
        <p className="break-all rounded-md bg-background p-2 font-mono text-xs">
          Lien d&apos;invitation : {link}
        </p>
      )}
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-56 flex-1"><Field label="Email" name="email" type="email" required state={state} /></div>
        <div>
          <label htmlFor="role" className="label">Rôle</label>
          <select id="role" name="role" defaultValue="member" className="input">
            {ROLES.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </select>
        </div>
        <Submit>Inviter</Submit>
      </div>
    </form>
  );
}

export function RoleForm({ memberId, role }: { memberId: string; role: string }) {
  const [state, action] = useActionState(changeRoleAction.bind(null, memberId), {});
  return (
    <form action={action} className="flex items-center gap-2">
      <label htmlFor={`role-${memberId}`} className="sr-only">Rôle</label>
      <select id={`role-${memberId}`} name="role" defaultValue={role}
        className="rounded-md border border-line bg-surface px-2 py-1 text-sm"
        onChange={(e) => e.currentTarget.form?.requestSubmit()}>
        {ROLES.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
      </select>
      {state.error && <span className="text-xs text-down">{state.error}</span>}
    </form>
  );
}

export function RemoveButton({ memberId }: { memberId: string }) {
  const [state, action] = useActionState(removeMemberAction.bind(null, memberId), {});
  return (
    <form action={action} className="flex items-center justify-end gap-2"
      onSubmit={(e) => { if (!confirm("Retirer cette personne de l'équipe ?")) e.preventDefault(); }}>
      {state.error && <span className="text-xs text-down">{state.error}</span>}
      <Submit className="btn-danger">Retirer</Submit>
    </form>
  );
}

export function RevokeInvitationButton({ id }: { id: string }) {
  const [state, action] = useActionState(revokeInvitationAction.bind(null, id), {});
  return (
    <form action={action} className="text-right">
      {state.error && <span className="mr-2 text-xs text-down">{state.error}</span>}
      <Submit className="btn-ghost">Annuler</Submit>
    </form>
  );
}
