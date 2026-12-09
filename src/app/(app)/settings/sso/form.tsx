"use client";

import { useActionState } from "react";
import { saveSSOAction, removeSSOAction } from "@/app/actions/sso";
import { Field, Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";
import type { SSOConnection } from "@/lib/identity/sso";

export function SSOForm({ conn }: { conn: SSOConnection | null }) {
  const [state, save] = useActionState(saveSSOAction, {} as FormState);
  const [removed, remove] = useActionState(removeSSOAction, {} as FormState);
  return (
    <>
      <form action={save} className="card space-y-4">
        <h2 className="font-semibold">{conn ? "Connexion" : "Nouvelle connexion"}</h2>
        <Message state={state} />
        <Field label="Issuer" name="issuer" type="url" required defaultValue={conn?.issuer}
          placeholder="https://accounts.google.com" state={state}
          hint="L'adresse dont /.well-known/openid-configuration décrit votre fournisseur." />
        <Field label="Client ID" name="client_id" required defaultValue={conn?.clientId} state={state} autoComplete="off" />
        <Field label="Client secret" name="client_secret" type="password" required={!conn} state={state}
          autoComplete="new-password" hint={conn ? "Laissez vide pour garder le secret actuel. Il est chiffré en base." : "Chiffré en base, jamais réaffiché."} />
        <div>
          <label htmlFor="default_role" className="label">Rôle à la première connexion</label>
          <select id="default_role" name="default_role" className="input" defaultValue={conn?.defaultRole ?? "member"}>
            <option value="member">member</option>
            <option value="admin">admin</option>
          </select>
        </div>
        <Field label="Domaines acceptés" name="allowed_domains" defaultValue={conn?.allowedDomains.join(", ")}
          placeholder="acme.com, acme.fr" state={state}
          hint="Vide : toute adresse que le fournisseur a vérifiée." />
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" name="enforced" defaultChecked={conn?.enforced} className="mt-1" />
          <span>
            <strong>SSO obligatoire.</strong> Le mot de passe n&apos;ouvre plus l&apos;organisation, sauf pour
            les owners (au cas où le fournisseur tombe). Les sessions par mot de passe des autres membres sont fermées.
          </span>
        </label>
        <Submit>Enregistrer</Submit>
      </form>
      {conn && (
        <form action={remove} className="card space-y-3">
          <h2 className="font-semibold">Supprimer</h2>
          <Message state={removed} />
          <p className="text-sm text-muted">
            Les membres arrivés par le SSO n&apos;ont pas de mot de passe : ils devront en créer un avec
            « Mot de passe oublié ».
          </p>
          <Submit className="btn-danger">Supprimer la connexion SSO</Submit>
        </form>
      )}
    </>
  );
}
