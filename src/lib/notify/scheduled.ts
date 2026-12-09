import { sql, withTenant, type Tx } from "../db";
import { accountIn } from "../billing/account";
import { PLANS } from "../billing/plans";
import { notify } from "./alerts";
import { MOBILE_MONEY_DUE, WEEKLY_REPORT, type ReportLine } from "./kinds";

// Les messages qui partent à heure fixe, lancés par le ménage horaire du worker.
// Chacun une seule fois : reminders_sent garde la trace de ce qui est parti.

/** Les rappels avant la fin d'un plan payé en Mobile Money (pas de prélèvement : il faut repayer). */
export const DUE_DAYS = [7, 1];

/** Une fois : vrai la première fois pour cette clé, faux ensuite. */
async function once(tx: Tx, tenantId: string, key: string): Promise<boolean> {
  const [r] = await tx`INSERT INTO reminders_sent (tenant_id, key) VALUES (${tenantId}, ${key}) ON CONFLICT DO NOTHING RETURNING 1`;
  return !!r;
}

export async function mobileMoneyReminders(now = new Date()): Promise<number> {
  // billing_accounts est sous RLS : on passe organisation par organisation.
  const orgs = await sql<{ id: string }[]>`SELECT id FROM organizations`;
  let sent = 0;
  for (const { id } of orgs) {
    sent += await withTenant(id, async (tx) => {
      const a = await accountIn(tx, id);
      if (a.provider !== "mobile_money" || a.plan === "free" || !a.currentPeriodEnd) return 0;
      const left = (a.currentPeriodEnd.getTime() - now.getTime()) / 86_400_000;
      // Le plus petit délai déjà atteint : à J-3, c'est le rappel de J-7 ; à J-0,5, celui de J-1.
      const days = [...DUE_DAYS].sort((x, y) => x - y).find((d) => left > 0 && left <= d);
      if (!days) return 0;
      const until = a.currentPeriodEnd.toISOString();
      if (!(await once(tx, id, `mm:${until.slice(0, 10)}:${days}`))) return 0;
      await notify(tx, id, MOBILE_MONEY_DUE, { plan: PLANS[a.plan].name, until, days });
      return 1;
    });
  }
  return sent;
}

/** « 2026-W50 », la semaine ISO de d. */
export function isoWeek(d: Date): string {
  const t = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()));
  const day = t.getUTCDay() || 7;
  t.setUTCDate(t.getUTCDate() + 4 - day);
  const year = t.getUTCFullYear();
  const week = Math.ceil(((t.getTime() - Date.UTC(year, 0, 1)) / 86_400_000 + 1) / 7);
  return `${year}-W${String(week).padStart(2, "0")}`;
}

/** Le rapport part le lundi, à partir de REPORT_HOUR UTC, sur les 7 jours d'avant. */
export const REPORT_HOUR = 7;

export async function weeklyReports(now = new Date(), force = false): Promise<number> {
  if (!force && (now.getUTCDay() !== 1 || now.getUTCHours() < REPORT_HOUR)) return 0;
  const to = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())); // lundi 0 h
  const from = new Date(to.getTime() - 7 * 86_400_000);
  const week = isoWeek(from);
  const orgs = await sql<{ id: string }[]>`SELECT id FROM organizations WHERE suspended_at IS NULL`;
  let sent = 0;
  for (const { id } of orgs) {
    sent += await withTenant(id, async (tx) => {
      const monitors = await tx<{ id: string; name: string }[]>`SELECT id, name FROM monitors ORDER BY name`;
      if (monitors.length === 0) return 0;
      if (!(await once(tx, id, `weekly:${week}`))) return 0;
      const stats = await tx<{ monitor_id: string; checks: number; up: number; avg_us: number | null }[]>`
        SELECT monitor_id, count(*)::int AS checks, count(*) FILTER (WHERE up)::int AS up,
               avg(total_us) FILTER (WHERE up)::float8 AS avg_us
        FROM check_results WHERE started_at >= ${from} AND started_at < ${to} AND NOT skipped
        GROUP BY monitor_id`;
      // Les pannes de la semaine : les alertes « down » ouvertes, moniteur par moniteur.
      const downs = await tx<{ monitor_id: string; n: number }[]>`
        SELECT m->>'monitorId' AS monitor_id, count(*)::int AS n
        FROM notifications, jsonb_array_elements(data->'monitors') AS m
        WHERE kind = 'monitor_down' AND created_at >= ${from} AND created_at < ${to}
        GROUP BY 1`;
      const lines: ReportLine[] = monitors.map((m) => {
        const s = stats.find((x) => x.monitor_id === m.id);
        return {
          name: m.name,
          checks: s?.checks ?? 0,
          uptime: s && s.checks > 0 ? (s.up * 100) / s.checks : null,
          avgMs: s?.avg_us != null ? s.avg_us / 1000 : null,
          incidents: downs.find((d) => d.monitor_id === m.id)?.n ?? 0,
        };
      });
      await notify(tx, id, WEEKLY_REPORT, { week, from: from.toISOString(), to: new Date(to.getTime() - 1).toISOString(), monitors: lines });
      return 1;
    });
  }
  return sent;
}
