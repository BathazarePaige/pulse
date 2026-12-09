// Webhooks sortants, emails de facturation et de quota, rappels et rapport hebdomadaire.
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import http from "node:http";
import type { AddressInfo } from "node:net";
import { unlimited } from "./helpers";
import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as members from "../src/lib/identity/members";
import * as monitors from "../src/lib/monitor/store";
import { ofSession } from "../src/lib/audit/actor";
import * as wh from "../src/lib/webhooks/endpoints";
import { sendWebhooksDue, RETRY_AFTER_S } from "../src/lib/webhooks/sender";
import { sign, verify, headersFor } from "../src/lib/webhooks/signing";
import { applySnapshot } from "../src/lib/billing/account";
import { mobileMoneyReminders, weeklyReports, isoWeek } from "../src/lib/notify/scheduled";
import { render } from "../src/lib/notify/templates";
import { KINDS } from "../src/lib/notify/kinds";

const run = Math.random().toString(36).slice(2, 8);
const PW = "correct horse battery";

// Un destinataire : il note ce qu'il reçoit, et répond ce qu'on lui dit.
const received: { headers: Headers; body: string }[] = [];
let answer = 200;
const server = http.createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    received.push({ headers: new Headers(req.headers as Record<string, string>), body });
    res.writeHead(answer).end(answer === 200 ? "ok" : "non");
  });
});
let url = "";

beforeAll(async () => {
  process.env.ALLOW_PRIVATE_TARGETS = "1";
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  url = `http://127.0.0.1:${(server.address() as AddressInfo).port}/hook`;
});
afterAll(async () => {
  server.close();
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@hooks.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

async function org(name: string) {
  const a = await auth.signUp({ email: `${name}-${run}@hooks.test`, password: PW, organizationName: name, organizationSlug: `${name}-${run}` });
  return (await auth.lookupSession(a.token))!;
}
const drain = async () => { for (let i = 0; i < 5 && (await sendWebhooksDue()) > 0; i++); };
const makeDue = (tenant: string) => sql`UPDATE webhook_sends SET due_at = now() WHERE tenant_id = ${tenant}`;

describe("signature Standard Webhooks", () => {
  it("le vecteur de test de la spécification", () => {
    const secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw";
    expect(sign(secret, "msg_p5jXN8AQM9LWM0D4loKWxJek", 1614265330, '{"test": 2432232314}'))
      .toBe("v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=");
  });
  it("vérification, fraîcheur, plusieurs secrets", () => {
    const now = Date.now(), ts = Math.floor(now / 1000), body = '{"a":1}';
    const h = new Headers(headersFor(["whsec_" + Buffer.from("un").toString("base64"), "whsec_" + Buffer.from("deux").toString("base64")], "msg_1", ts, body));
    expect(verify("whsec_" + Buffer.from("deux").toString("base64"), h, body, now)).toBe(true);
    expect(verify("whsec_" + Buffer.from("trois").toString("base64"), h, body, now)).toBe(false);
    expect(verify("whsec_" + Buffer.from("un").toString("base64"), h, body + " ", now)).toBe(false);
    expect(verify("whsec_" + Buffer.from("un").toString("base64"), h, body, now + 600_000)).toBe(false);
  });
});

describe("webhooks", () => {
  it("envoi signé, filtre, reprises, désactivation, rotation, renvoi", async () => {
    const s = await org("hook");
    const t = s.organizationId;
    await unlimited(t);
    delete process.env.ALLOW_PRIVATE_TARGETS; // comme en production
    await expect(wh.createEndpoint(s, { url: "http://example.com/x", events: [] })).rejects.toThrow(/https/);
    await expect(wh.createEndpoint(s, { url: "https://10.0.0.1/x", events: [] })).rejects.toThrow(/internet public/);
    await expect(wh.createEndpoint(s, { url: "https://a:b@example.com/x", events: [] })).rejects.toThrow(/identifiants/);
    process.env.ALLOW_PRIVATE_TARGETS = "1";
    await expect(wh.createEndpoint(s, { url, events: ["monitor.exploded"] })).rejects.toThrow(/inconnu/);
    const all = await wh.createEndpoint(s, { url, events: [] });
    const downOnly = await wh.createEndpoint(s, { url: url + "?down", events: ["monitor.down"] });
    expect(all.secret).toMatch(/^whsec_/);

    received.length = 0;
    const m = await monitors.createMonitor(t, { name: "Shop", url: "https://example.com/" }, ofSession(s));
    await drain();
    expect(received).toHaveLength(1); // pas pour l'endpoint qui ne veut que monitor.down
    const got = received[0];
    expect(verify(all.secret, got.headers, got.body)).toBe(true);
    expect(JSON.parse(got.body)).toMatchObject({ type: "monitor.created", data: { monitor: { id: m.id, name: "Shop" } } });
    let [d] = await wh.listDeliveries(s, all.endpoint.id);
    expect(d).toMatchObject({ status: "sent", attempts: 1, responseStatus: 200, eventType: "monitor.created" });

    // Le destinataire répond 500 : on réessaie plus tard, avec le même webhook-id.
    answer = 500;
    received.length = 0;
    await monitors.setPaused(t, m.id, true, ofSession(s));
    await drain();
    [d] = await wh.listDeliveries(s, all.endpoint.id);
    expect(d).toMatchObject({ status: "queued", attempts: 1, responseStatus: 500 });
    const [{ due }] = await sql<{ due: Date }[]>`SELECT due_at AS due FROM webhook_sends WHERE delivery_id = ${d.id}`;
    expect(due.getTime()).toBeGreaterThan(Date.now() + 3000);
    // Toutes les reprises ratent : échec définitif, un de plus au compteur.
    for (let i = 0; i < RETRY_AFTER_S.length; i++) { await makeDue(t); await drain(); }
    [d] = await wh.listDeliveries(s, all.endpoint.id);
    expect(d).toMatchObject({ status: "failed", attempts: RETRY_AFTER_S.length + 1 });
    expect(new Set(received.map((r) => r.headers.get("webhook-id")))).toEqual(new Set([d.eventId]));
    let [e] = (await wh.listEndpoints(s)).filter((x) => x.id === all.endpoint.id);
    expect(e).toMatchObject({ enabled: true, consecutiveFailures: 1 });

    // En échec depuis 6 jours, cinquième perte de suite : désactivé, et les owners prévenus.
    await withTenant(t, (tx) => tx`UPDATE webhook_endpoints SET consecutive_failures = 4, failing_since = now() - interval '6 days' WHERE id = ${all.endpoint.id}`);
    await withTenant(t, (tx) => tx`UPDATE webhook_deliveries SET attempts = ${RETRY_AFTER_S.length} , status = 'queued' WHERE id = ${d.id}`);
    await sql`INSERT INTO webhook_sends (delivery_id, tenant_id, due_at) VALUES (${d.id}, ${t}, now())`;
    await drain();
    [e] = (await wh.listEndpoints(s)).filter((x) => x.id === all.endpoint.id);
    expect(e.enabled).toBe(false);
    expect(e.disabledReason).toMatch(/5 livraisons perdues/);
    const notes = await withTenant(t, (tx) => tx<{ kind: string }[]>`SELECT kind FROM notifications WHERE kind = 'webhook_disabled'`);
    expect(notes).toHaveLength(1);

    // Désactivé : plus rien ne part, sauf un essai.
    answer = 200;
    received.length = 0;
    await monitors.setPaused(t, m.id, false, ofSession(s));
    await wh.sendTest(s, all.endpoint.id);
    await drain();
    expect(received.map((r) => JSON.parse(r.body).type)).toEqual(["webhook.test"]);

    // Réactivé, secret tourné : deux signatures, l'ancienne et la nouvelle ; puis renvoi.
    await wh.setEnabled(s, all.endpoint.id, true);
    const fresh = await wh.rotateSecret(s, all.endpoint.id);
    received.length = 0;
    await wh.resend(s, d.id);
    await drain();
    expect(received).toHaveLength(1);
    expect(received[0].headers.get("webhook-id")).toBe(d.eventId);
    expect(received[0].headers.get("webhook-signature")!.split(" ")).toHaveLength(2);
    expect(verify(fresh, received[0].headers, received[0].body)).toBe(true);
    expect(verify(all.secret, received[0].headers, received[0].body)).toBe(true);
    [e] = (await wh.listEndpoints(s)).filter((x) => x.id === all.endpoint.id);
    expect(e).toMatchObject({ enabled: true, consecutiveFailures: 0, rotating: true });

    // Un membre ne gère pas les webhooks.
    await wh.deleteEndpoint(s, downOnly.endpoint.id);
    const audit = await withTenant(t, (tx) => tx<{ action: string }[]>`SELECT action FROM audit_entries WHERE action LIKE 'webhook.%' ORDER BY seq`);
    expect(audit.map((a) => a.action)).toEqual([
      "webhook.created", "webhook.created", "webhook.disabled", "webhook.enabled", "webhook.secret_rotated", "webhook.deleted",
    ]);
  });
});

describe("emails de facturation, rappels, rapport", () => {
  it("suspension aux owners seulement ; rappel Mobile Money une fois ; rapport du lundi", async () => {
    const s = await org("bill");
    const t = s.organizationId;
    await unlimited(t);
    const inv = await members.inviteMember(s, `bob-${run}@hooks.test`, "member");
    await auth.acceptInvitation({ organizationSlug: `bill-${run}`, token: new URL(inv.link).searchParams.get("token")!, password: PW });

    await applySnapshot(t, { provider: "stripe", plan: "pro", status: "unpaid", currentPeriodEnd: null, cancelAtPeriodEnd: false });
    const to = await withTenant(t, (tx) => tx<{ kind: string; address: string }[]>`
      SELECT n.kind, d.address FROM notifications n JOIN deliveries d ON d.notification_id = n.id WHERE n.kind = 'suspended'`);
    expect(new Set(to.map((x) => x.address))).toEqual(new Set([`bill-${run}@hooks.test`]));
    await applySnapshot(t, { provider: "stripe", plan: "pro", status: "active", currentPeriodEnd: null, cancelAtPeriodEnd: false });
    const kinds = await withTenant(t, (tx) => tx<{ kind: string }[]>`SELECT kind FROM notifications ORDER BY created_at`);
    expect(kinds.map((k) => k.kind)).toEqual(["suspended", "reactivated"]);

    const end = new Date(Date.now() + 5 * 86_400_000);
    await applySnapshot(t, { provider: "mobile_money", plan: "pro", status: "active", currentPeriodEnd: end, cancelAtPeriodEnd: false });
    await mobileMoneyReminders();
    await mobileMoneyReminders();
    await mobileMoneyReminders(new Date(end.getTime() - 12 * 3600_000)); // la veille : celui de J-1
    const due = await withTenant(t, (tx) => tx<{ data: { days: number } }[]>`SELECT data FROM notifications WHERE kind = 'mobile_money_due' ORDER BY created_at`);
    expect(due.map((d) => d.data.days)).toEqual([7, 1]);

    // Le rapport : la semaine d'avant, par moniteur.
    const m = await monitors.createMonitor(t, { name: "API", url: "https://example.com/" }, ofSession(s));
    const monday = new Date();
    monday.setUTCDate(monday.getUTCDate() - ((monday.getUTCDay() + 6) % 7)); // ce lundi
    monday.setUTCHours(8, 0, 0, 0);
    const day = new Date(monday.getTime() - 2 * 86_400_000); // le samedi d'avant
    await withTenant(t, async (tx) => {
      for (let i = 0; i < 4; i++) {
        await tx`INSERT INTO check_results (id, tenant_id, monitor_id, started_at, method, up, status_code, error, remote_address,
                   dns_us, connect_us, tls_us, first_byte_us, total_us)
                 VALUES (gen_random_uuid(), ${t}, ${m.id}, ${new Date(day.getTime() + i * 60_000)}, 'HEAD', ${i !== 0}, 200, '', '', 0, 0, 0, 0, 120000)`;
      }
    });
    expect(await weeklyReports(new Date(monday.getTime() - 86_400_000))).toBe(0); // pas un lundi
    expect(await weeklyReports(monday)).toBeGreaterThanOrEqual(1);
    expect(await weeklyReports(monday)).toBe(0); // une fois par semaine
    const [r] = await withTenant(t, (tx) => tx<{ data: { week: string; monitors: { name: string; uptime: number; avgMs: number }[] } }[]>`
      SELECT data FROM notifications WHERE kind = 'weekly_report'`);
    expect(r.data.week).toBe(isoWeek(day));
    expect(r.data.monitors).toEqual([expect.objectContaining({ name: "API", checks: 4, uptime: 75, avgMs: 120 })]);
  });

  it("chaque modèle se rend, sans HTML injecté", () => {
    const org = "<b>Acme</b>";
    const samples: Record<string, object> = {
      monitor_down: { org, monitors: [{ monitorId: "x", name: "A", error: "e", since: new Date().toISOString() }] },
      monitor_up: { org, monitors: [{ monitorId: "x", name: "A", downForMs: 1000 }] },
      payment_failed: { org, plan: "Pro", amount: "29,00 €", attempt: 2 },
      suspended: { org, plan: "Pro" },
      reactivated: { org, plan: "Pro" },
      mobile_money_due: { org, plan: "Pro", until: new Date().toISOString(), days: 7 },
      quota_reached: { org, level: 80, checks: 8000, quota: 10000, period: "2026-12" },
      webhook_disabled: { org, url: "https://x.test/<script>", failures: 5 },
      weekly_report: { org, week: "2026-W49", from: new Date().toISOString(), to: new Date().toISOString(),
        monitors: [{ name: "<i>A</i>", checks: 10, uptime: 99.5, avgMs: 120, incidents: 1 }, { name: "B", checks: 0, uptime: null, avgMs: null, incidents: 0 }] },
    };
    for (const [k, kind] of Object.entries(KINDS)) {
      const r = render(kind, samples[k]);
      expect(r.subject.length, k).toBeGreaterThan(5);
      expect(r.html, k).not.toMatch(/<script>|<i>A|<b>Acme/);
    }
    expect(render(KINDS.weekly_report, samples.weekly_report).text).toContain("99,50 %");
  });
});
