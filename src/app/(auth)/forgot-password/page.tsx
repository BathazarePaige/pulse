"use client";

import { useActionState } from "react";
import { requestResetAction } from "@/app/actions/auth";
import { Field, Message, Submit } from "@/components/form";

export default function ForgotPasswordPage() {
  const [state, action] = useActionState(requestResetAction, {});
  return (
    <form action={action} className="card space-y-4">
      <h1 className="text-xl font-semibold">Mot de passe oublié</h1>
      <Message state={state} />
      <Field label="Email" name="email" type="email" required state={state} />
      <Submit>Envoyer le lien</Submit>
    </form>
  );
}
