import Stripe from "stripe";
import { randomBytes } from "node:crypto";
import { sql, withTenant } from "../db";
import { AppError, forbidden, invalid } from "../errors";
import * as audit from "../audit/trail";
import { ofSession, pulse } from "../audit/actor";
import { OrganizationManage } from "../authz";
import { baseUrl } from "../identity/mail";
import type { Session } from "../identity/auth";
import { accountIn, applySnapshot, getAccount, type Status } from "./account";
import { PAID, PLANS, TRIAL_DAYS, isPlan, lookupKey, planOfLookupKey, type Interval, type PlanId } from "./plans";
import { notify } from "../notify/alerts";
import { PAYMENT_FAILED } from "../notify/kinds";

// Stripe Billing : Checkout pour s'abonner, le portail client pour tout le reste
// (carte, changement de plan, résiliation, factures), et les webhooks pour savoir.

export const stripeConfigured = () => !!process.env.STRIPE_SECRET_KEY;

let client: Stripe | null = null;
export function stripe(): Stripe {
  if (client) return client;
  const key = process.env.STRIPE_SECRET_KEY;
  if (!key) throw new AppError("unavailable", "la facturation n'est pas configurée (STRIPE_SECRET_KEY)");
  // Une clé restreinte (rk_…) suffit : clients, sessions Checkout et portail, abonnements, prix, factures.
  client ??= new Stripe(key, { maxNetworkRetries: 2, timeout: 15_000, appInfo: { name: "Pulse" } });
  return client;
}

/** Pour les tests : un faux client. */
export function setStripeForTests(c: Stripe | null) {
  client = c;
}

/** Une erreur de Stripe devient un message pour l'interface ; le détail va au journal du serveur. */
async function viaStripe<T>(fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (err) {
    if (err instanceof AppError) throw err;
    console.error("[stripe]", err);
    if (err instanceof Stripe.errors.StripeError && err.type === "StripeInvalidRequestError") {
      throw new AppError("invalid", "Stripe a refusé la demande : vérifiez la configuration (voir le journal du serveur)");
    }
    throw new AppError("unavailable", "Stripe ne répond pas pour l'instant, réessayez dans un moment");
  }
}

function mustManage(s: Session) {
  if (!s.permissions.includes(OrganizationManage)) throw forbidden("seul un owner gère la facturation");
}

/** Le client Stripe de l'organisation, créé la première fois. */
async function ensureCustomer(s: Session): Promise<string> {
  const a = await getAccount(s.organizationId);
  if (a.stripeCustomerId) return a.stripeCustomerId;
  const c = await stripe().customers.create(
    { name: s.organizationName, email: s.email, metadata: { tenant_id: s.organizationId, slug: s.organizationSlug } },
    { idempotencyKey: `customer-${s.organizationId}` },
  );
  await withTenant(s.organizationId, async (tx) => {
    await accountIn(tx, s.organizationId, true);
    await tx`UPDATE billing_accounts SET stripe_customer_id = ${c.id} WHERE stripe_customer_id IS NULL`;
    await tx`INSERT INTO billing_customers (stripe_customer_id, tenant_id) VALUES (${c.id}, ${s.organizationId})
             ON CONFLICT DO NOTHING`;
  });
  return (await getAccount(s.organizationId)).stripeCustomerId!;
}

const tag = () => `pulse_subscribe_${Array.from(randomBytes(8), (b) => String.fromCharCode(97 + (b % 26))).join("")}`;

/** Une session Checkout pour s'abonner à un plan : l'adresse où envoyer le navigateur. */
export async function startCheckout(s: Session, plan: string, interval: Interval): Promise<string> {
  return viaStripe(() => checkout(s, plan, interval));
}

async function checkout(s: Session, plan: string, interval: Interval): Promise<string> {
  mustManage(s);
  if (!isPlan(plan) || !PAID.includes(plan)) throw invalid("plan inconnu", "plan");
  if (interval !== "month" && interval !== "year") throw invalid("période inconnue", "interval");
  const a = await getAccount(s.organizationId);
  if (a.provider === "stripe" && a.stripeSubscriptionId && ["trialing", "active", "past_due"].includes(a.status)) {
    throw new AppError("conflict", "l'organisation a déjà un abonnement : changez-le depuis le portail");
  }
  const customer = await ensureCustomer(s);
  const prices = await stripe().prices.list({ lookup_keys: [lookupKey(plan, interval)], active: true, limit: 1 });
  if (!prices.data[0]) throw new AppError("unavailable", `pas de prix Stripe pour ${lookupKey(plan, interval)} : lancez npm run stripe:setup`);
  const session = await stripe().checkout.sessions.create({
    mode: "subscription",
    customer,
    client_reference_id: s.organizationId,
    line_items: [{ price: prices.data[0].id, quantity: 1 }],
    subscription_data: a.trialUsed ? {} : { trial_period_days: TRIAL_DAYS },
    allow_promotion_codes: true,
    success_url: `${baseUrl()}/billing?checkout=success`,
    cancel_url: `${baseUrl()}/billing`,
    integration_identifier: tag(),
  });
  return session.url!;
}

/** Le portail client de Stripe : carte, plan, résiliation, factures. */
export async function openPortal(s: Session): Promise<string> {
  mustManage(s);
  const a = await getAccount(s.organizationId);
  if (!a.stripeCustomerId) throw invalid("pas encore d'abonnement Stripe");
  return viaStripe(async () =>
    (await stripe().billingPortal.sessions.create({ customer: a.stripeCustomerId!, return_url: `${baseUrl()}/billing` })).url);
}

export interface InvoiceLine { id: string; number: string | null; date: Date; total: number; currency: string; status: string | null; url: string | null }

/** Les dernières factures Stripe de l'organisation. */
export async function recentInvoices(tenantId: string): Promise<InvoiceLine[]> {
  const a = await getAccount(tenantId);
  if (!a.stripeCustomerId || !stripeConfigured()) return [];
  const list = await stripe().invoices.list({ customer: a.stripeCustomerId, limit: 12 });
  return list.data.map((i) => ({
    id: i.id!, number: i.number, date: new Date(i.created * 1000), total: i.total, currency: i.currency,
    status: i.status, url: i.hosted_invoice_url ?? null,
  }));
}

// --- Webhooks --------------------------------------------------------------------

/** Vérifie la signature d'un webhook. Lève si elle ne va pas. */
export function verifyWebhook(payload: string, signature: string): Stripe.Event {
  const secret = process.env.STRIPE_WEBHOOK_SECRET;
  if (!secret) throw new AppError("unavailable", "STRIPE_WEBHOOK_SECRET n'est pas défini");
  return Stripe.webhooks.constructEvent(payload, signature, secret);
}

async function tenantOfCustomer(customerId: string | null | undefined): Promise<string | null> {
  if (!customerId) return null;
  const [r] = await sql<{ tenant_id: string }[]>`SELECT tenant_id FROM billing_customers WHERE stripe_customer_id = ${customerId}`;
  return r?.tenant_id ?? null;
}

const idOf = (x: string | { id: string } | null | undefined) => (typeof x === "string" ? x : x?.id ?? null);

/**
 * Relit l'abonnement chez Stripe et l'applique. On ne se fie pas à l'objet de
 * l'événement : les événements arrivent dans le désordre, l'état actuel non.
 */
export async function syncSubscription(subscriptionId: string): Promise<void> {
  const sub = await stripe().subscriptions.retrieve(subscriptionId, { expand: ["items.data.price"] });
  const tenantId = await tenantOfCustomer(idOf(sub.customer));
  if (!tenantId) {
    console.warn("[stripe] abonnement d'un client inconnu", sub.id);
    return;
  }
  const item = sub.items.data[0];
  const found = planOfLookupKey(item?.price.lookup_key);
  const plan: PlanId = found?.plan ?? "free";
  if (!found) console.warn("[stripe] prix sans lookup_key Pulse", item?.price.id);
  await applySnapshot(tenantId, {
    provider: "stripe",
    plan,
    interval: found?.interval ?? "month",
    status: sub.status as Status,
    subscriptionId: sub.id,
    currentPeriodEnd: item ? new Date(item.current_period_end * 1000) : null,
    cancelAtPeriodEnd: sub.cancel_at_period_end,
    trial: sub.status === "trialing" || sub.trial_end !== null,
  }, pulse("stripe"));
}

/** Les événements qu'on traite. Abonnez l'endpoint à ceux-là, et à rien d'autre. */
export const EVENTS = [
  "checkout.session.completed",
  "customer.subscription.created",
  "customer.subscription.updated",
  "customer.subscription.deleted",
  "customer.subscription.paused",
  "customer.subscription.resumed",
  "invoice.paid",
  "invoice.payment_failed",
  "charge.dispute.created",
  "charge.refunded",
  "radar.early_fraud_warning.created",
] as const;

/** Traite un événement, une seule fois. Renvoie false s'il avait déjà été traité. */
export async function handleEvent(event: Stripe.Event): Promise<boolean> {
  const [fresh] = await sql`INSERT INTO stripe_events (id, type) VALUES (${event.id}, ${event.type})
                            ON CONFLICT DO NOTHING RETURNING 1`;
  if (!fresh) return false;
  try {
    await dispatch(event);
  } catch (err) {
    // Pas traité : on l'oublie, pour que la nouvelle tentative de Stripe le refasse.
    await sql`DELETE FROM stripe_events WHERE id = ${event.id}`;
    throw err;
  }
  return true;
}

async function dispatch(event: Stripe.Event): Promise<void> {
  switch (event.type) {
    case "checkout.session.completed": {
      const cs = event.data.object;
      const sub = idOf(cs.subscription);
      if (cs.mode === "subscription" && sub) await syncSubscription(sub);
      return;
    }
    case "customer.subscription.created":
    case "customer.subscription.updated":
    case "customer.subscription.deleted":
    case "customer.subscription.paused":
    case "customer.subscription.resumed":
      return syncSubscription(event.data.object.id);
    case "invoice.paid":
    case "invoice.payment_failed": {
      const inv = event.data.object;
      const tenantId = await tenantOfCustomer(idOf(inv.customer));
      if (!tenantId) return;
      const action = event.type === "invoice.paid" ? "invoice.paid" : "invoice.payment_failed";
      await audit.recordNow(tenantId, pulse("stripe"), action, { kind: "invoice", id: inv.id!, name: inv.number ?? undefined },
        audit.changed("amount", "", `${inv.total} ${inv.currency}`), audit.changed("attempt", "", inv.attempt_count));
      if (event.type === "invoice.payment_failed") {
        await withTenant(tenantId, async (tx) => {
          const a = await accountIn(tx, tenantId);
          const amount = new Intl.NumberFormat("fr-FR", { style: "currency", currency: inv.currency.toUpperCase() }).format(inv.total / 100);
          await notify(tx, tenantId, PAYMENT_FAILED, { plan: PLANS[a.plan].name, amount, attempt: inv.attempt_count });
        });
      }
      const sub = idOf(inv.parent?.subscription_details?.subscription);
      if (sub) await syncSubscription(sub);
      return;
    }
    case "charge.dispute.created":
    case "charge.refunded":
    case "radar.early_fraud_warning.created": {
      // Le chemin officiel : l'objet, puis sa charge, puis le client.
      const obj = event.data.object as { id: string; charge?: string | { id: string } | null; customer?: string | { id: string } | null };
      let customer = idOf(obj.customer);
      const charge = idOf(obj.charge);
      if (!customer && charge) customer = idOf((await stripe().charges.retrieve(charge)).customer);
      const tenantId = await tenantOfCustomer(customer);
      if (!tenantId) return;
      await audit.recordNow(tenantId, pulse("stripe"), event.type, { kind: "charge", id: charge ?? obj.id });
      console.warn(`[stripe] ${event.type} pour l'organisation ${tenantId} : à regarder dans le dashboard Stripe`);
      return;
    }
    default:
      return;
  }
}

/** Note dans le journal qu'un owner est parti chez Stripe. */
export const auditCheckoutStarted = (s: Session, plan: string, interval: string) =>
  audit.recordNow(s.organizationId, ofSession(s), "subscription.checkout_started", { kind: "subscription", id: s.organizationId, name: plan },
    audit.changed("interval", "", interval));
