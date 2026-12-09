"use server";

import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { startCheckout, openPortal, auditCheckoutStarted } from "@/lib/billing/stripe";
import * as mm from "@/lib/billing/mobile-money";
import { ofSession } from "@/lib/audit/actor";
import { revalidatePath } from "next/cache";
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

export async function mobileMoneyAction(_: FormState, f: FormData): Promise<FormState> {
  let url: string | null = null;
  const state = await act(async () => {
    const s = await requireSession();
    const channel = str(f, "channel") as mm.Channel;
    const next = await mm.createInvoice(s, str(f, "plan"), Number(str(f, "months")), {
      channel,
      phone: channel === "push" ? { country: str(f, "country"), national: str(f, "phone"), operator: str(f, "operator") } : undefined,
    });
    url = next.url;
    if (!next.url) {
      revalidatePath("/billing");
      return {
        ok: "Demande envoyée sur votre téléphone : validez-la avec votre code secret Mobile Money, puis vérifiez le paiement.",
        data: { waiting: next.id },
      };
    }
  });
  if (url) redirect(url);
  return state;
}

export async function checkMobileMoneyAction(invoiceId: string): Promise<FormState> {
  return act(async () => {
    const s = await requireSession();
    const status = await mm.confirmPayment(s.organizationId, invoiceId, undefined, ofSession(s));
    revalidatePath("/billing");
    return status === "paid" ? { ok: "Paiement reçu : merci !" } : { error: "Pas encore de paiement confirmé pour cette facture." };
  });
}
