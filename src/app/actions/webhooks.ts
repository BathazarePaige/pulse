"use server";

import { revalidatePath } from "next/cache";
import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import * as wh from "@/lib/webhooks/endpoints";
import { act, str, type FormState } from "./state";

const input = (f: FormData): wh.EndpointInput => ({
  url: str(f, "url"),
  description: str(f, "description"),
  events: f.getAll("events").map(String),
});

export async function createWebhookAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const { endpoint, secret } = await wh.createEndpoint(s, input(f));
    revalidatePath("/settings/webhooks");
    return { ok: "Endpoint créé. Copiez son secret maintenant : il ne sera plus affiché.", data: { secret, id: endpoint.id } };
  });
}

export async function updateWebhookAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const id = str(f, "id");
    await wh.updateEndpoint(s, id, input(f));
    revalidatePath(`/settings/webhooks/${id}`);
    return { ok: "Enregistré." };
  });
}

export async function rotateWebhookAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const id = str(f, "id");
    const secret = await wh.rotateSecret(s, id);
    revalidatePath(`/settings/webhooks/${id}`);
    return {
      ok: `Nouveau secret. L'ancien signe encore pendant ${wh.ROTATION_GRACE_HOURS} h : déployez celui-ci d'ici là.`,
      data: { secret },
    };
  });
}

export async function toggleWebhookAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const id = str(f, "id");
    const enabled = str(f, "enabled") === "true";
    await wh.setEnabled(s, id, enabled);
    revalidatePath(`/settings/webhooks/${id}`);
    return { ok: enabled ? "Réactivé." : "Désactivé : plus rien ne part vers cette URL." };
  });
}

export async function testWebhookAction(_: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const id = str(f, "id");
    await wh.sendTest(s, id);
    revalidatePath(`/settings/webhooks/${id}`);
    return { ok: "Événement webhook.test en file : il part dans la seconde. Rafraîchissez pour voir la réponse." };
  });
}

export async function resendWebhookAction(f: FormData): Promise<void> {
  const s = await requireSession();
  await wh.resend(s, str(f, "delivery"));
  revalidatePath(`/settings/webhooks/${str(f, "id")}`);
}

export async function deleteWebhookAction(_: FormState, f: FormData): Promise<FormState> {
  const r = await act(async () => {
    const s = await requireSession();
    await wh.deleteEndpoint(s, str(f, "id"));
  });
  if (r.error) return r;
  revalidatePath("/settings/webhooks");
  redirect("/settings/webhooks");
}
