"use client";

import { useActionState } from "react";
import { resetPasswordAction } from "@/app/actions/auth";
import { Field, Message, Submit } from "@/components/form";

export function ResetForm({ token }: { token: string }) {
  const [state, action] = useActionState(resetPasswordAction, {});
  return (
    <form action={action} className="card space-y-4">
      <h1 className="text-xl font-semibold">Nouveau mot de passe</h1>
      <Message state={state} />
      <input type="hidden" name="token" value={token} />
      <Field label="Mot de passe" name="password" type="password" autoComplete="new-password" minLength={12}
        required hint="12 caractères au moins" state={state} />
      <Submit>Changer le mot de passe</Submit>
    </form>
  );
}
