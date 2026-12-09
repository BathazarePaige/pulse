import { withTenant, type Tx } from "../db";
import * as audit from "../audit/trail";
import { pulse } from "../audit/actor";
import { limitsIn } from "./entitlements";
import { notify } from "../notify/alerts";
import { QUOTA_REACHED } from "../notify/kinds";
import { emit } from "../webhooks/events";

// La mesure d'usage : des compteurs par heure dans Postgres, écrits dans la
// transaction du résultat. Et le quota du mois : alertes à 80 % et 100 %, et au-delà
// d'une marge (HARD), les vérifications sont sautées jusqu'au mois suivant.

export const SOFT_LEVELS = [80, 100] as const;
export const HARD_PERCENT = 110; // 10 % de marge au-dessus du quota avant de sauter

const hourOf = (d: Date) => new Date(Math.floor(d.getTime() / 3600_000) * 3600_000);
export const monthStart = (d = new Date()) => new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1));
export const periodOf = (d = new Date()) => d.toISOString().slice(0, 7);

/** Compte une vérification (ou une vérification sautée), dans tx. */
export async function count(tx: Tx, tenantId: string, at: Date, kind: { up: boolean } | "skipped"): Promise<void> {
  const skipped = kind === "skipped" ? 1 : 0;
  const checks = skipped ? 0 : 1;
  const failures = kind !== "skipped" && !kind.up ? 1 : 0;
  await tx`INSERT INTO usage_hourly (tenant_id, hour, checks, failures, skipped)
           VALUES (${tenantId}, ${hourOf(at)}, ${checks}, ${failures}, ${skipped})
           ON CONFLICT (tenant_id, hour) DO UPDATE SET checks = usage_hourly.checks + excluded.checks,
             failures = usage_hourly.failures + excluded.failures, skipped = usage_hourly.skipped + excluded.skipped`;
}

export interface Usage { period: string; checks: number; failures: number; skipped: number; quota: number; percent: number }

export async function usageIn(tx: Tx, tenantId: string, now = new Date()): Promise<Usage> {
  const [u] = await tx<{ checks: string; failures: string; skipped: string }[]>`
    SELECT coalesce(sum(checks), 0) AS checks, coalesce(sum(failures), 0) AS failures, coalesce(sum(skipped), 0) AS skipped
    FROM usage_hourly WHERE hour >= ${monthStart(now)}`;
  const quota = (await limitsIn(tx, tenantId)).checksPerMonth;
  const checks = Number(u.checks);
  return {
    period: periodOf(now), checks, failures: Number(u.failures), skipped: Number(u.skipped), quota,
    percent: quota > 0 ? Math.floor((checks * 100) / quota) : 100,
  };
}

export const usageOf = (tenantId: string) => withTenant(tenantId, (tx) => usageIn(tx, tenantId));

/** Les vérifications par jour du mois, pour un graphique. */
export const dailyUsage = (tenantId: string, days = 30) => withTenant(tenantId, (tx) => tx<{ day: string; checks: number; failures: number; skipped: number }[]>`
  SELECT to_char(date_trunc('day', hour), 'YYYY-MM-DD') AS day, sum(checks)::int AS checks,
         sum(failures)::int AS failures, sum(skipped)::int AS skipped
  FROM usage_hourly WHERE hour >= now() - ${days + " days"}::interval GROUP BY 1 ORDER BY 1`);

/**
 * Avant une vérification : peut-elle se faire ? Au passage, note les seuils franchis
 * (une fois par mois et par seuil : journal d'audit, email et webhook).
 */
export async function admitCheck(tx: Tx, tenantId: string, now = new Date()): Promise<boolean> {
  const u = await usageIn(tx, tenantId, now);
  for (const level of SOFT_LEVELS) {
    if (u.percent < level) continue;
    const [fresh] = await tx`INSERT INTO quota_alerts (tenant_id, period, level) VALUES (${tenantId}, ${u.period}, ${level})
                             ON CONFLICT DO NOTHING RETURNING 1`;
    if (fresh) {
      await audit.record(tx, tenantId, pulse("metering"), "quota.reached", { kind: "quota", id: "checks_per_month", name: u.period },
        audit.changed("percent", "", level), audit.changed("checks", "", u.checks), audit.changed("quota", "", u.quota));
      await notify(tx, tenantId, QUOTA_REACHED, { level, checks: u.checks, quota: u.quota, period: u.period });
      await emit(tx, tenantId, "quota.reached", { period: u.period, level, checks: u.checks, quota: u.quota });
    }
  }
  return u.checks * 100 < u.quota * HARD_PERCENT;
}

export interface UsageSummary extends Usage {
  plan: string;
  limits: Awaited<ReturnType<typeof limitsIn>>;
  monitors: number;
  members: number;
}

/** Tout ce qu'une organisation consomme face à ce que son plan permet. */
export const usageSummary = (tenantId: string) => withTenant(tenantId, async (tx): Promise<UsageSummary> => {
  const u = await usageIn(tx, tenantId);
  const limits = await limitsIn(tx, tenantId);
  const [{ monitors, members }] = await tx<{ monitors: number; members: number }[]>`
    SELECT (SELECT count(*) FROM monitors)::int AS monitors,
           (SELECT count(*) FROM members)::int + (SELECT count(*) FROM invitations WHERE expires_at > now())::int AS members`;
  return { ...u, plan: limits.plan, limits, monitors, members };
});
