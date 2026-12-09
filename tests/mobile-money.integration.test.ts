// Mobile Money (Tara) contre une vraie base, avec un faux Tara.
import { afterAll, describe, expect, it } from "vitest";
import { sql } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import { getAccount, effectivePlan, applySnapshot } from "../src/lib/billing/account";
import { addMonths, confirmPayment, createInvoice, invoiceOfWebhook, listInvoices } from "../src/lib/billing/mobile-money";
import { setTaraFetchForTests } from "../src/lib/billing/tara";
import { listEntries } from "../src/lib/audit/trail";

const run = Math.random().toString(36).slice(2, 8);
process.env.TARA_API_KEY = "tara_test";
process.env.TARA_BUSINESS_ID = "biz_test";
afterAll(async () => {
  setTaraFetchForTests(null);
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@acme.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

// Le faux Tara : retient les liens demandés, et répond le statut qu'on lui dit.
const calls: { path: string; body: Record<string, unknown>; auth: string | null }[] = [];
const paid = new Set<string>();
setTaraFetchForTests((async (url: string, init: RequestInit) => {
  const path = new URL(url).pathname.replace("/api/tara", "");
  const body = JSON.parse(String(init.body));
  calls.push({ path, body, auth: new Headers(init.headers).get("authorization") });
  if (path === "/paymentlinks") {
    return Response.json({ message: "API_ORDER_SUCESSFULL", status: "SUCCESS", paymentUrl: `https://taramoney.com/pay/${body.productId}` });
  }
  if (path === "/transactions/status") {
    return Response.json({ productId: body.productId, status: paid.has(body.productId) ? "SUCCESS" : "PENDING" });
  }
  return Response.json({ status: "FAILURE" }, { status: 404 });
}) as typeof fetch);

describe("Mobile Money", () => {
  it("addMonths reste sur un jour qui existe", () => {
    expect(addMonths(new Date("2026-01-31T10:00:00Z"), 1).toISOString()).toBe("2026-02-28T10:00:00.000Z");
    expect(addMonths(new Date("2026-11-15T10:00:00Z"), 3).toISOString()).toBe("2027-02-15T10:00:00.000Z");
  });

  it("facture, lien, webhook, confirmation auprès de Tara, prolongation", async () => {
    const a = await auth.signUp({ email: `mm-${run}@acme.test`, password: "correct horse battery", organizationName: "MM", organizationSlug: `mm-${run}` });
    const s = (await auth.lookupSession(a.token))!;
    const t = s.organizationId;

    await expect(createInvoice(s, "pro", 2)).rejects.toMatchObject({ field: "months" });
    const inv = await createInvoice(s, "pro", 1);
    expect(inv.url).toBe(`https://taramoney.com/pay/${inv.id}`);
    const link = calls.find((c) => c.path === "/paymentlinks")!;
    expect(link.body).toMatchObject({ apiKey: "tara_test", businessId: "biz_test", productId: inv.id, productPrice: 19000 });
    expect(link.auth).toBe("Bearer tara_test");
    const hook = new URL(String(link.body.webHookUrl));
    expect(hook.pathname).toBe("/api/tara/webhook");

    // Le jeton de l'adresse du webhook, et lui seul, retrouve la facture.
    expect(await invoiceOfWebhook(inv.id, "faux")).toBeNull();
    expect(await invoiceOfWebhook(inv.id, hook.searchParams.get("token")!)).toEqual({ tenantId: t });

    // Tant que Tara ne dit pas SUCCESS, rien ne change, même si un webhook le prétend.
    expect(await confirmPayment(t, inv.id, "pay_1")).toBe("open");
    expect(effectivePlan(await getAccount(t)).id).toBe("free");

    paid.add(inv.id);
    expect(await confirmPayment(t, inv.id, "pay_1")).toBe("paid");
    expect(await confirmPayment(t, inv.id, "pay_1")).toBe("paid"); // deux webhooks : une seule prolongation
    let acc = await getAccount(t);
    expect(acc).toMatchObject({ provider: "mobile_money", plan: "pro", status: "active" });
    expect(effectivePlan(acc).id).toBe("pro");
    const end1 = acc.currentPeriodEnd!;
    expect(Math.round((end1.getTime() - Date.now()) / 86400_000)).toBeGreaterThanOrEqual(28);

    // Trois mois de plus du même plan s'ajoutent à la fin.
    const inv2 = await createInvoice(s, "pro", 3);
    paid.add(inv2.id);
    await confirmPayment(t, inv2.id, "pay_2");
    acc = await getAccount(t);
    expect(acc.currentPeriodEnd!.toISOString()).toBe(addMonths(end1, 3).toISOString());
    expect((await listInvoices(t)).map((i) => [i.number, i.status])).toEqual([
      [expect.stringMatching(/^MM-\d{4}-0002$/), "paid"], [expect.stringMatching(/^MM-\d{4}-0001$/), "paid"],
    ]);
    const actions = (await listEntries(t, { limit: 50 })).entries.map((e) => e.action);
    expect(actions.filter((x) => x === "invoice.paid")).toHaveLength(2);
    expect(actions).toContain("invoice.created");

    // Une organisation qui paie par carte ne crée pas de facture Mobile Money.
    await applySnapshot(t, { provider: "stripe", plan: "pro", status: "active", subscriptionId: `sub_mm_${run}`, currentPeriodEnd: null, cancelAtPeriodEnd: false });
    await expect(createInvoice(s, "pro", 1)).rejects.toMatchObject({ code: "conflict" });
  });
});
