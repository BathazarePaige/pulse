import { sql, withTenant, type Tx } from "../db";
import { AppError, forbidden, invalid, notFound } from "../errors";
import { newId, newToken, hashToken, isUuid } from "../ids";
import * as audit from "../audit/trail";
import { ofSession, pulse, type Actor } from "../audit/actor";
import { OrganizationManage } from "../authz";
import { baseUrl } from "../identity/mail";
import type { Session } from "../identity/auth";
import { accountIn, applySnapshotIn } from "./account";
import { PAID, PLANS, isPlan, type PlanId } from "./plans";
import { mobilePay, paymentLink, transactionStatus } from "./tara";
import { paysInFcfa, validPhone, type PhoneInput } from "./phones";
import { timingSafeEqual } from "node:crypto";

// Le Mobile Money : pas de prélèvement automatique. Pulse émet une facture de 1 à 12
// mois, le client la paie par un lien Tara (Orange Money, MTN MoMo, Wave, carte…),
// et chaque paiement confirmé auprès de Tara prolonge le plan d'autant.

export const MONTHS = [1, 3, 6, 12] as const;

/** Les trois canaux Tara : sur mon téléphone (push USSD, ou Wave), carte bancaire, page web Tara. */
export const CHANNELS = ["push", "card", "web"] as const;
export type Channel = (typeof CHANNELS)[number];

export interface Payment { channel: Channel; phone?: PhoneInput }

/** Ce que la personne fait ensuite : aller sur une page (carte, web, Wave), ou valider sur son téléphone. */
export type Next = { id: string; url: string } | { id: string; url: null; approveOnPhone: true };

/** L'adresse de notification : en HTTPS, Tara refuse le reste (ONLY_HTTPS_LINKS_ALLOWED). */
function webhookUrl(invoiceId: string, token: string): string {
  const url = `${baseUrl()}/api/tara/webhook?invoice=${invoiceId}&token=${token}`;
  if (!url.startsWith("https://") && process.env.ALLOW_PRIVATE_TARGETS !== "1") {
    throw new AppError("unavailable", "APP_URL doit être en https : Tara n'envoie ses notifications qu'en https");
  }
  return url;
}
const OPEN_DAYS = 7; // une facture non payée expire au bout d'une semaine

export interface MMInvoice {
  id: string;
  number: string;
  plan: PlanId;
  months: number;
  amountXaf: number;
  status: "open" | "paid" | "expired";
  channel: Channel;
  phone: string | null;
  operator: string | null;
  paymentUrl: string | null;
  paidUntil: Date | null;
  createdAt: Date;
  paidAt: Date | null;
}

const COLS = (tx: Tx) => tx`id, number, plan, months, amount_xaf AS "amountXaf", status, channel, phone, operator, payment_url AS "paymentUrl",
  paid_until AS "paidUntil", created_at AS "createdAt", paid_at AS "paidAt"`;

export const listInvoices = (tenantId: string) =>
  withTenant(tenantId, (tx) => tx<MMInvoice[]>`SELECT ${COLS(tx)} FROM mm_invoices ORDER BY created_at DESC LIMIT 24`);

/** Ajoute des mois à une date, en restant sur un jour qui existe (31 janvier + 1 mois = 28/29 février). */
export function addMonths(d: Date, months: number): Date {
  const r = new Date(d);
  const day = r.getUTCDate();
  r.setUTCDate(1);
  r.setUTCMonth(r.getUTCMonth() + months);
  const last = new Date(Date.UTC(r.getUTCFullYear(), r.getUTCMonth() + 1, 0)).getUTCDate();
  r.setUTCDate(Math.min(day, last));
  return r;
}

/**
 * Émet une facture et son lien de paiement. Une organisation qui paie par carte
 * (abonnement Stripe en cours) change de moyen de paiement en résiliant d'abord.
 */
export async function createInvoice(s: Session, rawPlan: string, rawMonths: number, pay: Payment = { channel: "web" }): Promise<Next> {
  if (!s.permissions.includes(OrganizationManage)) throw forbidden("seul un owner gère la facturation");
  if (!isPlan(rawPlan) || !PAID.includes(rawPlan)) throw invalid("plan inconnu", "plan");
  const months = Number(rawMonths);
  if (!(MONTHS as readonly number[]).includes(months)) throw invalid("durée inconnue", "months");
  if (!(CHANNELS as readonly string[]).includes(pay.channel)) throw invalid("canal de paiement inconnu", "channel");
  let phone: ReturnType<typeof validPhone> | null = null;
  if (pay.channel === "push") {
    phone = validPhone(pay.phone ?? { country: "", national: "", operator: "" });
    if ("error" in phone) throw invalid(phone.error, phone.field);
    if (!paysInFcfa(phone.country)) {
      throw invalid(`le paiement sur le téléphone n'est pas encore ouvert pour ${phone.country.name} (${phone.country.currency}) : payez par carte ou par la page web Tara`, "country");
    }
  }
  const plan = PLANS[rawPlan];
  const id = newId();
  const { token, hash } = newToken();
  const number = await withTenant(s.organizationId, async (tx) => {
    const a = await accountIn(tx, s.organizationId, true);
    if (a.provider === "stripe" && a.stripeSubscriptionId && ["trialing", "active", "past_due"].includes(a.status)) {
      throw new AppError("conflict", "l'organisation paie par carte : résiliez l'abonnement Stripe avant de passer au Mobile Money");
    }
    // Numéros sans trou par organisation : MM-2026-0001, MM-2026-0002…
    const year = new Date().getUTCFullYear();
    const [{ n }] = await tx<{ n: number }[]>`SELECT count(*)::int + 1 AS n FROM mm_invoices WHERE number LIKE ${`MM-${year}-%`}`;
    const number = `MM-${year}-${String(n).padStart(4, "0")}`;
    const p = phone && !("error" in phone) ? phone : null;
    await tx`INSERT INTO mm_invoices (id, tenant_id, number, plan, months, amount_xaf, created_by, channel, phone, country, operator)
             VALUES (${id}, ${s.organizationId}, ${number}, ${plan.id}, ${months}, ${plan.xaf * months}, ${s.userId},
                     ${pay.channel}, ${p?.e164 ?? null}, ${p?.country.code ?? null}, ${p?.operator.id ?? null})`;
    await tx`INSERT INTO mm_webhook_keys (invoice_id, tenant_id, token_hash) VALUES (${id}, ${s.organizationId}, ${hash})`;
    await audit.record(tx, s.organizationId, ofSession(s), "invoice.created", { kind: "invoice", id, name: number },
      audit.changed("plan", "", plan.id), audit.changed("months", "", months), audit.changed("amount", "", `${plan.xaf * months} XAF`));
    return number;
  });
  const name = `Pulse ${plan.name} · ${months} mois`;
  let url: string | null;
  try {
    const hook = webhookUrl(id, token);
    if (phone && !("error" in phone)) {
      // Le téléphone : la demande part tout de suite ; Wave renvoie une page de validation.
      url = (await mobilePay({
        productId: id, name, amountXaf: plan.xaf * months, phone: phone.e164, wave: !!phone.operator.wave, webhookUrl: hook,
      })).redirect;
    } else {
      const links = await paymentLink({
        productId: id, name, description: `${s.organizationName} · facture ${number}`, amountXaf: plan.xaf * months,
        webhookUrl: hook, returnUrl: `${baseUrl()}/billing?mm=${id}`,
      });
      url = pay.channel === "card" ? (links.card ?? links.general) : links.general;
    }
  } catch (err) {
    // Rien n'est parti : la facture est close tout de suite.
    await withTenant(s.organizationId, (tx) => tx`UPDATE mm_invoices SET status = 'expired' WHERE id = ${id}`);
    throw err;
  }
  await withTenant(s.organizationId, (tx) => tx`UPDATE mm_invoices SET payment_url = ${url} WHERE id = ${id}`);
  return url ? { id, url } : { id, url: null, approveOnPhone: true };
}

/** La facture d'un webhook, si le jeton de son adresse est le bon. */
export async function invoiceOfWebhook(invoiceId: string, token: string): Promise<{ tenantId: string } | null> {
  if (!isUuid(invoiceId) || !token) return null;
  const [k] = await sql<{ tenant_id: string; token_hash: Buffer }[]>`
    SELECT tenant_id, token_hash FROM mm_webhook_keys WHERE invoice_id = ${invoiceId}`;
  if (!k) return null;
  const got = hashToken(token);
  return got.length === k.token_hash.length && timingSafeEqual(got, k.token_hash) ? { tenantId: k.tenant_id } : null;
}

/**
 * Demande à Tara si la facture est payée, et si oui la marque payée et prolonge le
 * plan, dans une transaction. Rien ne se passe deux fois : une facture payée le reste.
 */
export async function confirmPayment(tenantId: string, invoiceId: string, paymentId?: string, actor: Actor = pulse("mobile_money")): Promise<MMInvoice["status"]> {
  if (!isUuid(invoiceId)) throw notFound("pas de facture de ce nom");
  const [inv] = await withTenant(tenantId, (tx) => tx<{ status: MMInvoice["status"] }[]>`SELECT status FROM mm_invoices WHERE id = ${invoiceId}`);
  if (!inv) throw notFound("pas de facture de ce nom");
  if (inv.status === "paid") return "paid";
  // C'est Tara qui dit si c'est payé, par un appel de notre côté : un webhook ne suffit pas.
  if ((await transactionStatus(invoiceId)) !== "SUCCESS") return inv.status;

  return withTenant(tenantId, async (tx): Promise<MMInvoice["status"]> => {
    const [i] = await tx<{ status: MMInvoice["status"]; plan: PlanId; months: number; number: string; amount_xaf: number }[]>`
      SELECT status, plan, months, number, amount_xaf FROM mm_invoices WHERE id = ${invoiceId} FOR UPDATE`;
    if (i.status === "paid") return "paid";
    const a = await accountIn(tx, tenantId, true);
    const now = new Date();
    // Le même plan, encore en cours : les mois s'ajoutent à la fin. Sinon, ils partent d'aujourd'hui.
    const from = a.provider === "mobile_money" && a.plan === i.plan && a.currentPeriodEnd && a.currentPeriodEnd > now
      ? a.currentPeriodEnd : now;
    const until = addMonths(from, i.months);
    await tx`UPDATE mm_invoices SET status = 'paid', paid_at = now(), paid_until = ${until},
             payment_id = ${paymentId ?? null} WHERE id = ${invoiceId}`;
    await audit.record(tx, tenantId, actor, "invoice.paid", { kind: "invoice", id: invoiceId, name: i.number },
      audit.changed("amount", "", `${i.amount_xaf} XAF`), audit.changed("provider", "", "mobile_money"),
      audit.changed("paid_until", "", until.toISOString()));
    await applySnapshotIn(tx, tenantId, {
      provider: "mobile_money", plan: i.plan, status: "active", subscriptionId: null,
      currentPeriodEnd: until, cancelAtPeriodEnd: true, // rien ne se renouvelle seul
    }, actor);
    return "paid";
  });
}

/** Les factures ouvertes depuis plus d'une semaine expirent (le worker, chaque heure). */
export async function expireInvoices(): Promise<number> {
  let n = 0;
  const orgs = await sql<{ tenant_id: string }[]>`SELECT DISTINCT tenant_id FROM mm_webhook_keys`;
  for (const { tenant_id } of orgs) {
    n += (await withTenant(tenant_id, (tx) => tx`UPDATE mm_invoices SET status = 'expired'
      WHERE status = 'open' AND created_at < now() - ${OPEN_DAYS + " days"}::interval`)).count;
  }
  return n;
}
