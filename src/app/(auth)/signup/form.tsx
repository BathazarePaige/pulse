"use client";

import { useActionState, useState } from "react";
import Link from "next/link";
import { signUpAction } from "@/app/actions/auth";
import { Field, Message, Submit } from "@/components/form";

function slugify(name: string) {
  return name.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase()
    .replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40);
}

export function SignUpForm() {
  const [state, action] = useActionState(signUpAction, {});
  const [slug, setSlug] = useState("");
  const [touched, setTouched] = useState(false);
  return (
    <form action={action} className="card space-y-4">
      <h1 className="text-xl font-semibold">Créer un compte</h1>
      <Message state={state} />
      <Field label="Email" name="email" type="email" autoComplete="email" required state={state} />
      <Field label="Mot de passe" name="password" type="password" autoComplete="new-password" minLength={12}
        maxLength={128} required hint="12 caractères au moins" state={state} />
      <Field label="Organisation" name="organization_name" required state={state}
        onChange={(e) => !touched && setSlug(slugify(e.target.value))} />
      <Field label="Identifiant de l'organisation" name="organization_slug" required value={slug}
        pattern="[a-z0-9]+(-[a-z0-9]+)*" minLength={3} maxLength={40}
        hint="Lettres minuscules, chiffres et tirets" state={state}
        onChange={(e) => { setTouched(true); setSlug(e.target.value); }} />
      <Submit>Créer le compte</Submit>
      <p className="text-sm text-muted">
        Déjà un compte ? <Link href="/login" className="text-accent hover:underline">Se connecter</Link>
      </p>
    </form>
  );
}
