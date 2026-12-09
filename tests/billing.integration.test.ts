// Facturation contre une vraie base : plan effectif, suspension, webhooks Stripe
// (signature, doublons), avec un faux client Stripe.
import { afterAll, describe, expect, it } from "vitest";
import Stripe from "stripe";
import { sql } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as monitors from "../src/lib/monitor/store";
import { ofSession } from "../src/lib/audit/actor";
import { listEntries } from "../src/lib/audit/trail";
import { claim } from "../src/lib/monitor/scheduler";
import { applySnapshot, effectivePlan, getAccount, type Account } from "../src/lib/billing/account";
import { handleEvent, setStripeForTests, verifyWebhook } from "../src/lib/billing/stripe";
import { planOfLookupKey, lookupKey } from "../src/lib/billing/plans";

const run = Math.random().toString(36).slice(2, 8);
afterAll(async () => {
  setStripeForTests(null);
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@acme.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

const base: Account = {
  provider: "stripe", plan: "pro", status: "active", stripeCustomerId: null, stripeSubscriptionId: null,
  currentPeriodEnd: null, cancelAtPeriodEnd: false, trialUsed: false, suspendedAt: null,
};

describe("plans", () => {
  it("plan effectif", () => {
    expect(effectivePlan(base).id).toBe("pro");
    expect(effectivePlan({ ...base, status: "past_due" }).id).toBe("pro");
    expect(effectivePlan({ ...base, status: "canceled" }).id).toBe("free");
    expect(effectivePlan({ ...base, suspendedAt: new Date() }).id).toBe("free");
    const now = new Date("2026-12-09T12:00:00Z");
    const mm = { ...base, provider: "mobile_money" as const };
    expect(effectivePlan({ ...mm, currentPeriodEnd: new Date("2026-12-07T12:00:00Z") }, now).id).toBe("pro"); // délai de grâce
    expect(effectivePlan({ ...mm, currentPeriodEnd: new Date("2026-12-05T12:00:00Z") }, now).id).toBe("free");
    expect(planOfLookupKey(lookupKey("business", "year"))).toEqual({ plan: "business", interval: "year" });
    expect(planOfLookupKey("autre")).toBeNull();
  });
});

describe("abonnement", () => {
  it("essai, impayé qui suspend, paiement qui rouvre, webhooks", async () => {
    const a = await auth.signUp({ email: `b-${run}@acme.test`, password: "correct horse battery", organizationName: "B", organizationSlug: `b-${run}` });
    const s = (await auth.lookupSession(a.token))!;
    const t = s.organizationId;
    expect((await getAccount(t)).status).toBe("none");
    expect(effectivePlan(await getAccount(t)).id).toBe("free");

    // Le client Stripe de l'organisation, comme ensureCustomer le ferait.
    const customer = `cus_${run}`;
    await sql.begin(async (tx) => {
      await tx`SELECT set_config('app.tenant_id', ${t}, true)`;
      await tx`INSERT INTO billing_accounts (tenant_id, stripe_customer_id) VALUES (${t}, ${customer})`;
    });
    await sql`INSERT INTO billing_customers (stripe_customer_id, tenant_id) VALUES (${customer}, ${t})`;

    // Un faux Stripe : l'abonnement tel qu'il est « maintenant » chez Stripe.
    let current = { status: "trialing", lookup: lookupKey("pro", "month") };
    setStripeForTests({
      subscriptions: {
        retrieve: async (id: string) => ({
          id, customer, status: current.status, cancel_at_period_end: false, trial_end: 1_900_000_000,
          items: { data: [{ current_period_end: 1_900_000_000, price: { id: "price_x", lookup_key: current.lookup } }] },
        }),
      },
    } as unknown as Stripe);
    const ev = (id: string, type: string, object: object) => ({ id: `${id}-${run}`, type, data: { object } }) as unknown as Stripe.Event;

    expect(await handleEvent(ev("evt_1", "checkout.session.completed", { mode: "subscription", subscription: `sub_${run}` }))).toBe(true);
    expect(await handleEvent(ev("evt_1", "checkout.session.completed", { mode: "subscription", subscription: `sub_${run}` }))).toBe(false);
    let acc = await getAccount(t);
    expect(acc).toMatchObject({ plan: "pro", status: "trialing", stripeSubscriptionId: `sub_${run}`, trialUsed: true });
    expect(effectivePlan(acc).id).toBe("pro");

    // Un moniteur, pour voir le planificateur s'arrêter.
    const m = await monitors.createMonitor(t, { name: "M", url: "http://127.0.0.1:9/" }, ofSession(s));
    const claimedFor = async () => (await claim({ perTenant: 1000, batch: 1000, concurrency: 1 })).filter((x) => x.tenant_id === t);
    current = { status: "unpaid", lookup: lookupKey("pro", "month") };
    await handleEvent(ev("evt_2", "customer.subscription.updated", { id: `sub_${run}` }));
    acc = await getAccount(t);
    expect(acc.suspendedAt).not.toBeNull();
    expect(effectivePlan(acc).id).toBe("free");
    expect(await claimedFor()).toEqual([]);

    current = { status: "active", lookup: lookupKey("business", "year") };
    await handleEvent(ev("evt_3", "customer.subscription.updated", { id: `sub_${run}` }));
    acc = await getAccount(t);
    expect(acc).toMatchObject({ plan: "business", status: "active", suspendedAt: null });
    expect((await claimedFor()).map((x) => x.monitor_id)).toEqual([m.id]);

    const actions = (await listEntries(t, { limit: 100 })).entries.map((e) => e.action);
    expect(actions).toEqual(expect.arrayContaining([
      "subscription.plan_changed", "subscription.status_changed", "organization.suspended", "organization.reactivated",
    ]));
    expect((await listEntries(t, { action: "organization.suspended" })).entries[0].actor).toMatchObject({ kind: "pulse", id: "stripe" });

    // Une erreur pendant le traitement : l'événement n'est pas retenu, Stripe le renverra.
    setStripeForTests({ subscriptions: { retrieve: async () => { throw new Error("réseau"); } } } as unknown as Stripe);
    await expect(handleEvent(ev("evt_4", "customer.subscription.updated", { id: `sub_${run}` }))).rejects.toThrow("réseau");
    const [{ n }] = await sql<{ n: number }[]>`SELECT count(*)::int AS n FROM stripe_events WHERE id = ${"evt_4-" + run}`;
    expect(n).toBe(0);
    await applySnapshot(t, { provider: "stripe", plan: "business", status: "canceled", currentPeriodEnd: null, cancelAtPeriodEnd: false });
    expect(effectivePlan(await getAccount(t)).id).toBe("free");
  });

  it("vérifie la signature des webhooks", () => {
    process.env.STRIPE_WEBHOOK_SECRET = "whsec_test";
    const payload = JSON.stringify({ id: "evt_sig", object: "event", type: "invoice.paid", data: { object: {} } });
    const header = Stripe.webhooks.generateTestHeaderString({ payload, secret: "whsec_test" });
    expect(verifyWebhook(payload, header).id).toBe("evt_sig");
    expect(() => verifyWebhook(payload.replace("invoice", "charge"), header)).toThrow();
    expect(() => verifyWebhook(payload, Stripe.webhooks.generateTestHeaderString({ payload, secret: "whsec_autre" }))).toThrow();
  });
});
