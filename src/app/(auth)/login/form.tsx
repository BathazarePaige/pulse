"use client";

import { useActionState } from "react";
import Link from "next/link";
import { logInAction, chooseOrganizationAction } from "@/app/actions/auth";
import { Field, Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";

export function LogInForm({ notice }: { notice?: string }) {
  const [state, action] = useActionState(logInAction, notice ? { ok: notice } : {});
  const [choice, choose] = useActionState(chooseOrganizationAction, {} as FormState);
  const pick = state.data as { choiceToken: string; choices: { name: string; slug: string }[] } | undefined;

  if (pick) {
    return (
      <div className="card space-y-4">
        <h1 className="text-xl font-semibold">Choisissez une organisation</h1>
        <Message state={choice} />
        <ul className="space-y-2">
          {pick.choices.map((c) => (
            <li key={c.slug}>
              <form action={choose}>
                <input type="hidden" name="choice_token" value={pick.choiceToken} />
                <input type="hidden" name="organization_slug" value={c.slug} />
                <button className="btn-ghost w-full justify-between">
                  <span>{c.name}</span>
                  <span className="text-xs text-muted">{c.slug}</span>
                </button>
              </form>
            </li>
          ))}
        </ul>
      </div>
    );
  }

  return (
    <form action={action} className="card space-y-4">
      <h1 className="text-xl font-semibold">Connexion</h1>
      <Message state={state} />
      <Field label="Email" name="email" type="email" autoComplete="email" required state={state} />
      <Field label="Mot de passe" name="password" type="password" autoComplete="current-password" required state={state} />
      <Submit>Se connecter</Submit>
      <div className="flex justify-between text-sm">
        <Link href="/forgot-password" className="text-muted hover:underline">Mot de passe oublié ?</Link>
        <Link href="/signup" className="text-accent hover:underline">Créer un compte</Link>
      </div>
    </form>
  );
}
