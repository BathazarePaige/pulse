"use client";

import { useActionState } from "react";
import Link from "next/link";
import {
  createWebhookAction, deleteWebhookAction, rotateWebhookAction, testWebhookAction, toggleWebhookAction, updateWebhookAction,
} from "@/app/actions/webhooks";
import { Field, Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";
import type { Endpoint } from "@/lib/webhooks/endpoints";

function Secret({ secret }: { secret: string }) {
  return (
    <div className="space-y-1">
      <label htmlFor="secret" className="label">Secret de signature</label>
      <input id="secret" readOnly value={secret} className="input font-mono" onFocus={(e) => e.currentTarget.select()} />
      <p className="text-xs text-muted">Il ne sera plus affiché. Pulse le garde chiffré.</p>
    </div>
  );
}

function Events({ events, checked }: { events: Record<string, string>; checked?: string[] }) {
  return (
    <fieldset>
      <legend className="label">Événements</legend>
      <p className="mb-2 text-xs text-muted">Aucun coché : tous, y compris ceux qui viendront.</p>
      <div className="grid gap-1 sm:grid-cols-2">
        {Object.entries(events).map(([k, label]) => (
          <label key={k} className="flex items-start gap-2 text-sm">
            <input type="checkbox" name="events" value={k} defaultChecked={checked?.includes(k)} className="mt-1" />
            <span><code className="font-mono">{k}</code><br /><span className="text-muted">{label}</span></span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}

export function CreateWebhook({ events }: { events: Record<string, string> }) {
  const [state, create] = useActionState(createWebhookAction, {} as FormState);
  const secret = state.data?.secret as string | undefined;
  return (
    <form action={create} className="card space-y-4">
      <h2 className="font-semibold">Nouvel endpoint</h2>
      <Message state={state} />
      {secret && (
        <>
          <Secret secret={secret} />
          <Link className="text-sm underline" href={`/settings/webhooks/${state.data?.id}`}>Voir l&apos;endpoint et l&apos;essayer</Link>
        </>
      )}
      <Field label="URL" name="url" type="url" required placeholder="https://exemple.com/webhooks/pulse" state={state} />
      <Field label="Description" name="description" maxLength={200} state={state} />
      <Events events={events} />
      <Submit>Créer</Submit>
    </form>
  );
}

export function EditWebhook({ endpoint, events }: { endpoint: Endpoint; events: Record<string, string> }) {
  const [state, save] = useActionState(updateWebhookAction, {} as FormState);
  return (
    <form action={save} className="card space-y-4">
      <h2 className="font-semibold">Réglages</h2>
      <Message state={state} />
      <input type="hidden" name="id" value={endpoint.id} />
      <Field label="URL" name="url" type="url" required defaultValue={endpoint.url} state={state} />
      <Field label="Description" name="description" maxLength={200} defaultValue={endpoint.description} state={state} />
      <Events events={events} checked={endpoint.events} />
      <Submit>Enregistrer</Submit>
    </form>
  );
}

export function EndpointActions({ endpoint }: { endpoint: Endpoint }) {
  const [tested, test] = useActionState(testWebhookAction, {} as FormState);
  const [toggled, toggle] = useActionState(toggleWebhookAction, {} as FormState);
  const [rotated, rotate] = useActionState(rotateWebhookAction, {} as FormState);
  const [deleted, del] = useActionState(deleteWebhookAction, {} as FormState);
  const secret = rotated.data?.secret as string | undefined;
  return (
    <section className="card space-y-3">
      <h2 className="font-semibold">Actions</h2>
      {[tested, toggled, rotated, deleted].map((s, i) => <Message key={i} state={s} />)}
      {secret && <Secret secret={secret} />}
      <div className="flex flex-wrap gap-2">
        <form action={test}><input type="hidden" name="id" value={endpoint.id} /><Submit className="btn">Envoyer un essai</Submit></form>
        <form action={toggle}>
          <input type="hidden" name="id" value={endpoint.id} />
          <input type="hidden" name="enabled" value={String(!endpoint.enabled)} />
          <Submit className="btn-ghost">{endpoint.enabled ? "Désactiver" : "Réactiver"}</Submit>
        </form>
        <form action={rotate}><input type="hidden" name="id" value={endpoint.id} /><Submit className="btn-ghost">Changer le secret</Submit></form>
        <form action={del} onSubmit={(e) => { if (!confirm("Supprimer cet endpoint et son journal ?")) e.preventDefault(); }}>
          <input type="hidden" name="id" value={endpoint.id} /><Submit className="btn-danger">Supprimer</Submit>
        </form>
      </div>
    </section>
  );
}
