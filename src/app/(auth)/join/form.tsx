"use client";

import { useActionState } from "react";
import { acceptInvitationAction } from "@/app/actions/auth";
import { Field, Message, Submit } from "@/components/form";

export function JoinForm({ org, token, signedInAs }: { org: string; token: string; signedInAs?: string }) {
  const [state, action] = useActionState(acceptInvitationAction, {});
  return (
    <form action={action} className="card space-y-4">
      <h1 className="text-xl font-semibold">Rejoindre {org}</h1>
      <Message state={state} />
      <input type="hidden" name="org" value={org} />
      <input type="hidden" name="token" value={token} />
      {signedInAs ? (
        <p className="text-sm text-muted">Vous êtes connecté en tant que {signedInAs}.</p>
      ) : (
        <Field label="Choisissez un mot de passe" name="password" type="password" autoComplete="new-password"
          minLength={12} required hint="12 caractères au moins" state={state} />
      )}
      <Submit>Accepter l&apos;invitation</Submit>
    </form>
  );
}
