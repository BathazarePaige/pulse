import { sql, withTenant } from "./db";
import { signCheckpoints } from "./audit/trail";
import { expireInvoices } from "./billing/mobile-money";
import { mobileMoneyReminders, weeklyReports } from "./notify/scheduled";

// Le ménage, fait par le worker une fois par heure : les partitions de
// vérifications à venir et celles qui ont dépassé la rétention, et tout ce qui a expiré.

export interface MaintenanceReport {
  partitionsDropped: number;
  sessions: number;
  emailTokens: number;
  loginAttempts: number;
  idempotencyKeys: number;
  inbox: number;
  auditCheckpoints: number;
  reminders: number;
  weeklyReports: number;
}

/** Combien de jours on garde les vérifications brutes. 7 par défaut, comme le projet Go. */
export const retentionDays = () => Math.max(1, Number(process.env.CHECK_RETENTION_DAYS ?? 7));
/** Combien de jours on garde les messages lus de la boîte de réception. */
const INBOX_DAYS = 90;
/** Combien de jours on garde les agrégats horaires (disponibilité, temps de réponse). 400 par défaut. */
export const analyticsDays = () => Math.max(31, Number(process.env.ANALYTICS_RETENTION_DAYS ?? 400));
/** Combien de jours on garde le journal des livraisons de webhooks. */
const WEBHOOK_LOG_DAYS = 30;

export async function runMaintenance(): Promise<MaintenanceReport> {
  // Le rapport de la semaine d'abord : il lit des vérifications que la rétention va effacer.
  const reports = await weeklyReports().catch((err) => {
    console.error("[rapport] non envoyé :", err);
    return 0;
  });
  const [{ dropped }] = await sql<{ dropped: number }[]>`
    SELECT maintain_check_partitions(${retentionDays()}, 3) AS dropped`;
  // Ces tables n'appartiennent à aucune organisation : un seul DELETE chacune.
  const sessions = await sql`DELETE FROM sessions WHERE expires_at < now()`;
  const emailTokens = await sql`DELETE FROM email_tokens WHERE expires_at < now()`;
  const loginAttempts = await sql`DELETE FROM login_attempts WHERE expires_at < now()`;
  await sql`DELETE FROM pending_logins WHERE expires_at < now()`;
  await sql`DELETE FROM sso_states WHERE expires_at < now()`;
  // Un seau intact depuis une heure est plein de toute façon : il revient tout seul.
  await sql`DELETE FROM rate_buckets WHERE updated_at < now() - interval '1 hour'`;
  // Celles-ci sont sous Row-Level Security : on passe organisation par organisation,
  // ce qui garde le worker dans les mêmes règles que l'application.
  let idempotencyKeys = 0;
  let inbox = 0;
  const orgs = await sql<{ id: string }[]>`SELECT id FROM organizations`;
  for (const { id } of orgs) {
    await withTenant(id, async (tx) => {
      idempotencyKeys += (await tx`DELETE FROM idempotency_keys WHERE created_at < now() - interval '1 day'`).count;
      inbox += (await tx`DELETE FROM inbox WHERE read_at < now() - ${INBOX_DAYS + " days"}::interval`).count;
      await tx`DELETE FROM check_stats_hourly WHERE hour < now() - ${analyticsDays() + " days"}::interval`;
      await tx`DELETE FROM webhook_deliveries WHERE status <> 'queued' AND created_at < now() - ${WEBHOOK_LOG_DAYS + " days"}::interval`;
    });
  }
  // Un point de contrôle signé par jour sur chaque journal d'audit qui a avancé.
  await expireInvoices();
  const reminders = await mobileMoneyReminders();
  let auditCheckpoints = 0;
  try {
    auditCheckpoints = await signCheckpoints();
  } catch (err) {
    console.error("[audit] points de contrôle non signés :", err);
  }
  return {
    auditCheckpoints,
    reminders,
    weeklyReports: reports,
    partitionsDropped: dropped,
    sessions: sessions.count,
    emailTokens: emailTokens.count,
    loginAttempts: loginAttempts.count,
    idempotencyKeys,
    inbox,
  };
}

/** Une fois tout de suite, puis toutes les heures, jusqu'à ce que signal soit annulé. */
export async function runMaintenanceLoop(signal: AbortSignal, log: (m: string) => void): Promise<void> {
  while (!signal.aborted) {
    try {
      const r = await runMaintenance();
      log(`ménage : ${JSON.stringify(r)}`);
    } catch (err) {
      log(`ménage en échec : ${err}`);
    }
    await new Promise<void>((resolve) => {
      const t = setTimeout(resolve, 3600_000);
      signal.addEventListener("abort", () => { clearTimeout(t); resolve(); }, { once: true });
    });
  }
}
