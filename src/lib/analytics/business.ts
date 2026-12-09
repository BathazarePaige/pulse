import { sql, withTenant } from "../db";
import { PLANS, type PlanId } from "../billing/plans";
import type { Entry } from "../audit/chain";

// Les chiffres de l'équipe Pulse (épisode 29 du projet Go) : revenu mensuel récurrent,
// abonnés, essais, conversion des essais et churn. Lus organisation par organisation,
// avec le rôle de l'application : la Row-Level Security reste en place.

export interface BusinessMetrics {
  at: string;
  organizations: number;
  paying: number; // plan payant en cours (Stripe actif ou en retard, Mobile Money payé)
  trialing: number;
  mrrEurCents: number; // Stripe, l'annuel compté pour un douzième
  mrrXaf: number; // Mobile Money, au tarif mensuel
  byPlan: Record<PlanId, number>;
  trialsEnded: number; // essais finis sur la période
  trialsConverted: number; // dont passés en actif
  churned: number; // passés d'un plan payant au gratuit sur la période
  churnRate: number | null; // churned / (paying + churned)
  days: number;
}

const PAYING = ["active", "past_due"];

export async function businessMetrics(days = 30, now = new Date()): Promise<BusinessMetrics> {
  const since = new Date(now.getTime() - days * 86_400_000);
  const orgs = await sql<{ id: string }[]>`SELECT id FROM organizations`;
  const m: BusinessMetrics = {
    at: now.toISOString(), organizations: orgs.length, paying: 0, trialing: 0, mrrEurCents: 0, mrrXaf: 0,
    byPlan: { free: 0, starter: 0, pro: 0, business: 0 }, trialsEnded: 0, trialsConverted: 0, churned: 0, churnRate: null, days,
  };
  for (const { id } of orgs) {
    await withTenant(id, async (tx) => {
      const [a] = await tx<{ provider: string; plan: PlanId; status: string; billing_interval: "month" | "year"; current_period_end: Date | null }[]>`
        SELECT provider, plan, status, billing_interval, current_period_end FROM billing_accounts`;
      const mmLive = a?.provider === "mobile_money" && a.plan !== "free" && !!a.current_period_end && a.current_period_end > now;
      const stripeLive = a?.provider === "stripe" && a.plan !== "free" && PAYING.includes(a.status);
      if (a?.status === "trialing" && a.provider === "stripe") m.trialing++;
      if (stripeLive || mmLive) {
        m.paying++;
        m.byPlan[a.plan]++;
        if (stripeLive) m.mrrEurCents += a.billing_interval === "year" ? Math.round(PLANS[a.plan].eur.year / 12) : PLANS[a.plan].eur.month;
        else m.mrrXaf += PLANS[a.plan].xaf;
      } else {
        m.byPlan.free++;
      }
      // Les changements de la période, dans le journal d'audit.
      const rows = await tx<{ body: Buffer }[]>`
        SELECT body FROM audit_entries
        WHERE action IN ('subscription.status_changed', 'subscription.plan_changed') AND occurred_at >= ${since}`;
      for (const { body } of rows) {
        const e = JSON.parse(body.toString()) as Entry;
        const c = (f: string) => e.changes?.find((x) => x.field === f);
        const status = c("status"), effective = c("effective_plan");
        if (status?.before === "trialing" && status.after !== "trialing") {
          m.trialsEnded++;
          if (status.after === "active") m.trialsConverted++;
        }
        if (effective && effective.before !== "free" && effective.after === "free") m.churned++;
      }
    });
  }
  m.churnRate = m.paying + m.churned > 0 ? m.churned / (m.paying + m.churned) : null;
  return m;
}
