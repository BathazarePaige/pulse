"use client";

import { useActionState } from "react";
import { createKeyAction, revokeKeyAction } from "@/app/actions/team";
import { Field, Message, Submit } from "@/components/form";

export function CreateKeyForm({ scopes }: { scopes: readonly string[] }) {
  const [state, action] = useActionState(createKeyAction, {});
  const secret = state.data?.secret as string | undefined;
  return (
    <form action={action} className="space-y-3">
      <Message state={state} />
      {secret && <p className="break-all rounded-md bg-background p-2 font-mono text-sm">{secret}</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Nom" name="name" required maxLength={100} placeholder="CI, Terraform…" state={state} />
        <Field label="Expire dans (jours)" name="expires_in_days" type="number" min={1} hint="Vide = jamais" state={state} />
      </div>
      <fieldset>
        <legend className="label">Permissions</legend>
        <div className="flex gap-4 text-sm">
          {scopes.map((sc) => (
            <label key={sc} className="flex items-center gap-1.5">
              <input type="checkbox" name="scopes" value={sc} defaultChecked={sc.endsWith(":read")} /> {sc}
            </label>
          ))}
        </div>
      </fieldset>
      <Submit>Créer la clé</Submit>
    </form>
  );
}

export function RevokeKeyButton({ id }: { id: string }) {
  const [state, action] = useActionState(revokeKeyAction.bind(null, id), {});
  return (
    <form action={action} className="text-right"
      onSubmit={(e) => { if (!confirm("Révoquer cette clé ? Les appels qui l'utilisent échoueront.")) e.preventDefault(); }}>
      {state.error && <span className="mr-2 text-xs text-down">{state.error}</span>}
      <Submit className="btn-danger">Révoquer</Submit>
    </form>
  );
}
