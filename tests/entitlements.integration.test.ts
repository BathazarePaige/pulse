// Droits par plan, quota de vérifications et limites de débit, contre une vraie base.
import { afterAll, describe, expect, it, vi } from "vitest";
import { override } from "./helpers";

// Hors d'une requête Next, connection() n'a rien à attendre.
vi.mock("next/server", async (orig) => ({ ...(await orig<typeof import("next/server")>()), connection: async () => {} }));
vi.mock("server-only", () => ({}));

import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as members from "../src/lib/identity/members";
import * as keys from "../src/lib/identity/api-keys";
import * as monitors from "../src/lib/monitor/store";
import { setConnection } from "../src/lib/identity/sso";
import { ofSession } from "../src/lib/audit/actor";
import { AppError } from "../src/lib/errors";
import { admitCheck, count, usageSummary } from "../src/lib/billing/usage";
import { json, route } from "../src/lib/api/http";
import { MonitorsRead } from "../src/lib/authz";

const run = Math.random().toString(36).slice(2, 8);
afterAll(async () => {
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@acme.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql`DELETE FROM rate_buckets WHERE key LIKE ${"%" + run + "%"}`;
  await sql.end();
});

async function org(name: string) {
  const a = await auth.signUp({ email: `${name}-${run}@acme.test`, password: "correct horse battery", organizationName: name, organizationSlug: `${name}-${run}` });
  return (await auth.lookupSession(a.token))!;
}

/** Le refus attendu : un 402 qui dit quelle limite et vers quel plan monter. */
async function refused(p: Promise<unknown>, entitlement: string, upgrade: string | null) {
  const err = await p.then(() => null, (e: unknown) => e);
  expect(err).toBeInstanceOf(AppError);
  expect((err as AppError).code).toBe("payment_required");
  expect((err as AppError).extra).toMatchObject({ entitlement, upgrade: upgrade && { plan: upgrade } });
}

describe("droits du plan gratuit", () => {
  it("moniteurs, intervalle, membres, SSO", async () => {
    const s = await org("free");
    const me = ofSession(s);
    for (let i = 0; i < 3; i++) await monitors.createMonitor(s.organizationId, { name: `M${i}`, url: "https://example.com/" }, me);
    await refused(monitors.createMonitor(s.organizationId, { name: "M3", url: "https://example.com/" }, me), "monitors", "starter");
    const [m] = (await monitors.listMonitors(s.organizationId)).monitors;
    expect(m.intervalSeconds).toBe(300); // le minimum du plan, pas 60
    await refused(monitors.updateMonitor(s.organizationId, m.id, { intervalSeconds: 60 }, me), "min_interval_seconds", "pro");

    await members.inviteMember(s, `x-${run}@acme.test`, "member"); // 2 avec la fondatrice
    await refused(members.inviteMember(s, `y-${run}@acme.test`, "member"), "members", "starter");

    await refused(setConnection(s, { issuer: "https://idp.test", clientId: "c", clientSecret: "s", defaultRole: "member", allowedDomains: "", enforced: false }),
      "sso", "business");

    // Une exception posée à la main lève la limite.
    await override(s.organizationId, { monitors: 4 });
    await monitors.createMonitor(s.organizationId, { name: "M3", url: "https://example.com/" }, me);
    const u = await usageSummary(s.organizationId);
    expect(u).toMatchObject({ plan: "free", monitors: 4, members: 2, limits: { monitors: 4 } });
  });
});

describe("quota de vérifications", () => {
  it("alertes à 80 et 100 %, puis vérifications sautées au-delà de 110 %", async () => {
    const s = await org("quota");
    const t = s.organizationId;
    await override(t, { checks_per_month: 10 });
    const add = (n: number) => withTenant(t, async (tx) => { for (let i = 0; i < n; i++) await count(tx, t, new Date(), { up: i % 2 === 0 }); });
    const admit = () => withTenant(t, (tx) => admitCheck(tx, t));
    const alerts = async () => (await withTenant(t, (tx) => tx<{ level: number }[]>`SELECT level FROM quota_alerts ORDER BY level`)).map((r) => r.level);

    await add(7);
    expect(await admit()).toBe(true);
    expect(await alerts()).toEqual([]);
    await add(1); // 80 %
    expect(await admit()).toBe(true);
    expect(await admit()).toBe(true);
    expect(await alerts()).toEqual([80]); // une seule fois
    await add(2); // 100 %
    expect(await admit()).toBe(true); // la marge
    expect(await alerts()).toEqual([80, 100]);
    await add(1); // 110 %
    expect(await admit()).toBe(false);

    const m = await monitors.createMonitor(t, { name: "M", url: "http://127.0.0.1:9/" }, ofSession(s));
    await refused(monitors.runCheck(t, m.id), "checks_per_month", "starter");
    const u = await usageSummary(t);
    expect(u).toMatchObject({ checks: 11, quota: 10, percent: 110 });
    expect(u.failures).toBeGreaterThan(0);
    const audit = await withTenant(t, (tx) => tx<{ action: string }[]>`SELECT action FROM audit_entries WHERE action = 'quota.reached'`);
    expect(audit).toHaveLength(2);
  });
});

describe("limites de débit", () => {
  it("un seau par clé, 429 avec Retry-After, en-têtes RateLimit", async () => {
    const s = await org("rate");
    await override(s.organizationId, { key_burst: 3, key_rate: 1 });
    const k = await keys.createKey(s, `CI-${run}`, ["monitors:read"]);
    const GET = route(MonitorsRead, async () => json({ ok: true }));
    const call = () => GET(new Request("http://pulse.test/v1/thing", { headers: { authorization: `Bearer ${k.secret}` } }),
      { params: Promise.resolve({}) });

    const ok = await call();
    expect(ok.status).toBe(200);
    expect(ok.headers.get("RateLimit-Policy")).toBe('"key";q=3;w=3, "organization";q=60;w=30');
    expect(ok.headers.get("RateLimit")).toMatch(/^"key";r=2;t=\d+, "organization";r=59;t=\d+$/);
    await call();
    await call();
    const no = await call();
    expect(no.status).toBe(429);
    expect(no.headers.get("Retry-After")).toBe("1");
    expect(await no.json()).toMatchObject({ status: 429, limit: "key" });

    // Une autre clé de la même organisation a son propre seau.
    const k2 = await keys.createKey(s, `CI2-${run}`, ["monitors:read"]);
    const other = await GET(new Request("http://pulse.test/v1/thing", { headers: { authorization: `Bearer ${k2.secret}` } }),
      { params: Promise.resolve({}) });
    expect(other.status).toBe(200);
  });
});
