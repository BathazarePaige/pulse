"use server";

import { ofSession } from "@/lib/audit/actor";
import { redirect } from "next/navigation";
import { revalidatePath } from "next/cache";
import { requirePermission } from "@/lib/session";
import { MonitorsWrite } from "@/lib/authz";
import * as store from "@/lib/monitor/store";
import { act, str, num, type FormState } from "./state";

const settings = (f: FormData) => ({
  name: str(f, "name"),
  url: str(f, "url"),
  intervalSeconds: num(f, "interval_seconds"),
  timeoutSeconds: num(f, "timeout_seconds"),
  expectedStatus: num(f, "expected_status") ?? 0,
  confirmAfter: num(f, "confirm_after"),
});

export async function createMonitorAction(_: FormState, f: FormData): Promise<FormState> {
  let id = "";
  const state = await act(async () => {
    const who = await requirePermission(MonitorsWrite);
    id = (await store.createMonitor(who.organizationId, settings(f), ofSession(who))).id;
  });
  if (id) redirect(`/monitors/${id}`);
  return state;
}

export async function updateMonitorAction(id: string, _: FormState, f: FormData): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(MonitorsWrite);
    await store.updateMonitor(who.organizationId, id, settings(f), ofSession(who));
    revalidatePath(`/monitors/${id}`);
    return { ok: "Réglages enregistrés." };
  });
}

export async function runCheckAction(id: string): Promise<FormState> {
  return act(async () => {
    const who = await requirePermission(MonitorsWrite);
    const c = await store.runCheck(who.organizationId, id);
    revalidatePath(`/monitors/${id}`);
    return { ok: c.up ? `Up : ${c.statusCode}` : `Down : ${c.error}` };
  });
}

export async function setPausedAction(id: string, paused: boolean): Promise<void> {
  const who = await requirePermission(MonitorsWrite);
  await store.setPaused(who.organizationId, id, paused, ofSession(who));
  revalidatePath(`/monitors/${id}`);
}

export async function deleteMonitorAction(id: string): Promise<void> {
  const who = await requirePermission(MonitorsWrite);
  await store.deleteMonitor(who.organizationId, id, ofSession(who));
  redirect("/monitors");
}
