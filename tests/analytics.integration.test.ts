// Les agrégats horaires, les rapports (p50/p95) et les chiffres internes.
import { afterAll, describe, expect, it } from "vitest";
import { unlimited } from "./helpers";
import { sql, withTenant } from "../src/lib/db";
import * as auth from "../src/lib/identity/auth";
import * as monitors from "../src/lib/monitor/store";
import { ofSession } from "../src/lib/audit/actor";
import { binOf, quantile, BINS, emptyHistogram } from "../src/lib/analytics/latency";
import { rangeOf, report } from "../src/lib/analytics/report";
import { businessMetrics } from "../src/lib/analytics/business";
import { applySnapshot } from "../src/lib/billing/account";

const run = Math.random().toString(36).slice(2, 8);
afterAll(async () => {
  await sql`DELETE FROM users WHERE email LIKE ${"%-" + run + "@stats.test"}`;
  await sql`DELETE FROM organizations WHERE slug LIKE ${"%-" + run}`;
  await sql.end();
});

describe("histogramme", () => {
  it("cases et quantiles", () => {
    expect(binOf(0)).toBe(1);
    expect(binOf(24.9)).toBe(1);
    expect(binOf(25)).toBe(2);
    expect(binOf(99_999)).toBe(BINS);
    const h = emptyHistogram();
    h[binOf(120) - 1] = 50; // 100..150
    h[binOf(900) - 1] = 50; // 750..1000
    expect(quantile(h, 0.5)).toBe(150);
    expect(quantile(h, 0.95)).toBeCloseTo(975);
    expect(quantile(emptyHistogram(), 0.5)).toBeNull();
  });
  it("from, to, bucket", () => {
    const now = new Date("2026-12-09T12:00:00Z");
    expect(rangeOf(new URLSearchParams(), now)).toMatchObject({ bucket: "hour", to: now });
    expect(rangeOf(new URLSearchParams({ from: "2026-11-01T00:00:00Z" }), now).bucket).toBe("day");
    expect(() => rangeOf(new URLSearchParams({ from: "2026-01-01T00:00:00Z", bucket: "hour" }), now)).toThrow(/créneaux/);
    expect(() => rangeOf(new URLSearchParams({ to: "hier" }), now)).toThrow(/ISO/);
  });
});

describe("rapports", () => {
  it("disponibilité, moyenne, p50 et p95 par heure et par jour, pour un moniteur ou tous", async () => {
    const a = await auth.signUp({ email: `s-${run}@stats.test`, password: "correct horse battery", organizationName: "S", organizationSlug: `s-${run}` });
    const s = (await auth.lookupSession(a.token))!;
    const t = s.organizationId;
    await unlimited(t);
    const m = await monitors.createMonitor(t, { name: "A", url: "https://example.com/" }, ofSession(s));
    const h0 = new Date(Date.UTC(2026, 11, 1, 10, 0, 0));
    const probe = (at: Date, up: boolean, ms: number) => withTenant(t, (tx) => monitors.record(tx, t, m.id, {
      startedAt: at, method: "HEAD", up, statusCode: up ? 200 : 503, error: up ? "" : "503", remoteAddress: "",
      timings: { dns: 0, connect: 0, tls: 0, firstByte: 0, total: ms },
    }));
    // 10 h : 9 réussites à 100-180 ms, 1 échec. 11 h : 4 réussites à 900 ms.
    for (let i = 0; i < 9; i++) await probe(new Date(h0.getTime() + i * 60_000), true, 100 + i * 10);
    await probe(new Date(h0.getTime() + 9 * 60_000), false, 5000);
    for (let i = 0; i < 4; i++) await probe(new Date(h0.getTime() + 3600_000 + i * 60_000), true, 900);

    const range = { from: h0, to: new Date(h0.getTime() + 3 * 3600_000), bucket: "hour" as const };
    const r = await report(t, range, m.id);
    expect(r.points).toHaveLength(2);
    expect(r.points[0]).toMatchObject({ checks: 10, uptime: 90, avgMs: 140 });
    expect(r.points[0].p50Ms).toBeGreaterThanOrEqual(100);
    expect(r.points[0].p50Ms).toBeLessThanOrEqual(150);
    expect(r.points[1]).toMatchObject({ checks: 4, uptime: 100, avgMs: 900 });
    expect(r.summary.checks).toBe(14);
    expect(r.summary.p95Ms).toBeGreaterThan(750);

    const day = await report(t, { ...range, bucket: "day" });
    expect(day.points).toEqual([expect.objectContaining({ t: "2026-12-01T00:00:00.000Z", checks: 14 })]);
    // Les agrégats survivent aux vérifications brutes.
    await withTenant(t, (tx) => tx`DELETE FROM check_results WHERE monitor_id = ${m.id}`);
    expect((await report(t, range, m.id)).summary.checks).toBe(14);
    await expect(report(t, range, "00000000-0000-7000-8000-000000000000")).rejects.toThrow(/moniteur/);
  });

  it("chiffres internes : conversion des essais et churn", async () => {
    const a = await auth.signUp({ email: `b-${run}@stats.test`, password: "correct horse battery", organizationName: "B", organizationSlug: `b-${run}` });
    const t = (await auth.lookupSession(a.token))!.organizationId;
    const before = await businessMetrics();
    const snap = (status: "trialing" | "active" | "canceled", interval: "month" | "year" = "year") =>
      applySnapshot(t, { provider: "stripe", plan: "pro", status, currentPeriodEnd: null, cancelAtPeriodEnd: false, interval });
    await snap("trialing");
    expect((await businessMetrics()).trialing).toBe(before.trialing + 1);
    await snap("active");
    const mid = await businessMetrics();
    expect(mid.paying).toBe(before.paying + 1);
    expect(mid.mrrEurCents - before.mrrEurCents).toBe(Math.round(29000 / 12));
    expect(mid.trialsConverted).toBe(before.trialsConverted + 1);
    await snap("canceled");
    const after = await businessMetrics();
    expect(after.churned).toBe(before.churned + 1);
    expect(after.paying).toBe(before.paying);
  });
});
