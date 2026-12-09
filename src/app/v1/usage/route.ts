import { route, json } from "@/lib/api/http";
import { MonitorsRead } from "@/lib/authz";
import { LIMIT_KEYS } from "@/lib/billing/plans";
import { dailyUsage, usageSummary } from "@/lib/billing/usage";

// L'usage du mois face aux limites du plan, et les vérifications jour par jour.
export const GET = route(MonitorsRead, async (_req, who) => {
  const [u, days] = await Promise.all([usageSummary(who.organizationId), dailyUsage(who.organizationId)]);
  const limits = Object.fromEntries(
    (Object.keys(LIMIT_KEYS) as (keyof typeof LIMIT_KEYS)[]).map((k) => [LIMIT_KEYS[k], u.limits[k]]),
  );
  return json({
    plan: u.plan,
    period: u.period,
    checks: { used: u.checks, quota: u.quota, percent: u.percent, failures: u.failures, skipped: u.skipped },
    monitors: { used: u.monitors, limit: u.limits.monitors },
    members: { used: u.members, limit: u.limits.members },
    limits,
    daily: days,
  });
});
