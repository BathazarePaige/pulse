"use client";

import { useActionState } from "react";
import Link from "next/link";
import { logInAction, chooseOrganizationAction, finishLogInAction } from "@/app/actions/auth";
import { Field, Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";

export function LogInForm({ notice, ssoError, organization }: { notice?: string; ssoError?: string; organization?: string }) {
  const [state, action] = useActionState(logInAction, notice ? { ok: notice } : {});
  const [choice, choose] = useActionState(chooseOrganizationAction, {} as FormState);
  const [second, finish] = useActionState(finishLogInAction, {} as FormState);
  const pick = state.data?.choices ? (state.data as { choiceToken: string; choices: { name: string; slug: string }[] }) : undefined;
  const pendingToken = (second.data?.pendingToken ?? choice.data?.pendingToken ?? state.data?.pendingToken) as string | undefined;

  if (pendingToken) {
    return (
      <form action={finish} className="card space-y-4">
        <h1 className="text-xl font-semibold">Double authentification</h1>
        <p className="text-sm text-muted">
          Entrez les six chiffres de votre application d&apos;authentification, ou un de vos codes de secours.
        </p>
        <Message state={second} />
        <input type="hidden" name="pending_token" value={pendingToken} />
        <Field label="Code" name="code" inputMode="text" autoComplete="one-time-code" autoFocus required
          placeholder="123456" state={second} />
        <Submit>Vérifier</Submit>
        <Link href="/login" className="block text-sm text-muted hover:underline">Recommencer la connexion</Link>
      </form>
    );
  }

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

  const passwordForm = (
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
  return (
    <div className="space-y-4">
      {passwordForm}
      <details className="card" open={!!ssoError}>
        <summary className="cursor-pointer text-sm font-medium">Se connecter avec le SSO de son organisation</summary>
        <form action="/sso/start" method="get" className="mt-4 space-y-3">
          <Message state={{ error: ssoError }} />
          <Field label="Organisation (slug)" name="organization" defaultValue={organization} required
            placeholder="acme" autoComplete="organization" />
          <button type="submit" className="btn-ghost w-full">Continuer chez le fournisseur d&apos;identité</button>
        </form>
      </details>
    </div>
  );
}
