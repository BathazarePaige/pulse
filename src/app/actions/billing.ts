"use server";

import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { startCheckout, openPortal, auditCheckoutStarted } from "@/lib/billing/stripe";
import { act, str, type FormState } from "./state";

export async function subscribeAction(_: FormState, f: FormData): Promise<FormState> {
  let url = "";
  const state = await act(async () => {
    const s = await requireSession();
    const plan = str(f, "plan"), interval = str(f, "interval") === "year" ? "year" : "month";
    url = await startCheckout(s, plan, interval);
    await auditCheckoutStarted(s, plan, interval);
  });
  if (url) redirect(url);
  return state;
}

export async function portalAction(): Promise<FormState> {
  let url = "";
  const state = await act(async () => {
    url = await openPortal(await requireSession());
  });
  if (url) redirect(url);
  return state;
}
