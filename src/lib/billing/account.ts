import { withTenant, type Tx } from "../db";
import * as audit from "../audit/trail";
import { pulse, type Actor } from "../audit/actor";
import { PLANS, isPlan, type Limits, type Plan, type PlanId } from "./plans";
import { notify } from "../notify/alerts";
import { REACTIVATED, SUSPENDED } from "../notify/kinds";

// L'abonnement d'une organisation, tel que Pulse le connaît. Stripe (ou le Mobile
// Money) le fait vivre ; ici on décide ce que l'organisation a le droit de faire.

export type Status =
  | "none" | "trialing" | "active" | "past_due" | "unpaid" | "canceled" | "incomplete" | "incomplete_expired" | "paused";

export interface Account {
  provider: "stripe" | "mobile_money";
  plan: PlanId;
  status: Status;
  stripeCustomerId: string | null;
  stripeSubscriptionId: string | null;
  currentPeriodEnd: Date | null;
  cancelAtPeriodEnd: boolean;
  trialUsed: boolean;
  suspendedAt: Date | null;
}

const EMPTY: Account = {
  provider: "stripe", plan: "free", status: "none", stripeCustomerId: null, stripeSubscriptionId: null,
  currentPeriodEnd: null, cancelAtPeriodEnd: false, trialUsed: false, suspendedAt: null,
};

/** Les statuts où le plan payé s'applique. past_due aussi : Stripe relance, on ne coupe pas encore. */
const LIVE: Status[] = ["trialing", "active", "past_due"];
/** Le Mobile Money laisse quelques jours après l'échéance pour payer. */
export const MOBILE_MONEY_GRACE_DAYS = 3;

/** Le plan qui s'applique vraiment, quel que soit ce qui est écrit. */
export function effectivePlan(a: Account, now = new Date()): Plan {
  if (a.suspendedAt) return PLANS.free;
  if (a.provider === "mobile_money") {
    const until = a.currentPeriodEnd ? a.currentPeriodEnd.getTime() + MOBILE_MONEY_GRACE_DAYS * 86400_000 : 0;
    return a.status === "active" && until > now.getTime() ? PLANS[a.plan] : PLANS.free;
  }
  return LIVE.includes(a.status) ? PLANS[a.plan] : PLANS.free;
}

export const limitsOf = (a: Account): Limits => effectivePlan(a).limits;

type Row = {
  provider: Account["provider"]; plan: string; status: Status; stripe_customer_id: string | null;
  stripe_subscription_id: string | null; current_period_end: Date | null; cancel_at_period_end: boolean;
  trial_used: boolean; suspended_at: Date | null;
};

const fromRow = (r: Row | undefined): Account => r ? {
  provider: r.provider, plan: isPlan(r.plan) ? r.plan : "free", status: r.status,
  stripeCustomerId: r.stripe_customer_id, stripeSubscriptionId: r.stripe_subscription_id,
  currentPeriodEnd: r.current_period_end, cancelAtPeriodEnd: r.cancel_at_period_end,
  trialUsed: r.trial_used, suspendedAt: r.suspended_at,
} : { ...EMPTY };

/** Le compte, dans une transaction déjà dans l'organisation. lock : pour le modifier. */
export async function accountIn(tx: Tx, tenantId: string, lock = false): Promise<Account> {
  if (lock) {
    await tx`INSERT INTO billing_accounts (tenant_id) VALUES (${tenantId}) ON CONFLICT DO NOTHING`;
  }
  const [r] = await tx<Row[]>`SELECT provider, plan, status, stripe_customer_id, stripe_subscription_id,
      current_period_end, cancel_at_period_end, trial_used, suspended_at
    FROM billing_accounts ${lock ? tx`FOR UPDATE` : tx``}`;
  return fromRow(r);
}

export const getAccount = (tenantId: string) => withTenant(tenantId, (tx) => accountIn(tx, tenantId));

/** Ce que dit un abonnement, quelle que soit sa source. */
export interface Snapshot {
  provider: Account["provider"];
  plan: PlanId;
  status: Status;
  subscriptionId?: string | null;
  currentPeriodEnd: Date | null;
  cancelAtPeriodEnd: boolean;
  trial?: boolean;
  interval?: "month" | "year"; // Stripe seulement ; le Mobile Money se paie au mois
}

/**
 * Applique l'état d'un abonnement à l'organisation : plan, statut, et suspension.
 * Un impayé au bout des relances (unpaid) suspend : plus de vérifications jusqu'au
 * paiement. Tout changement visible est noté dans le journal d'audit.
 */
export function applySnapshot(tenantId: string, snap: Snapshot, actor: Actor = pulse("billing")): Promise<Account> {
  return withTenant(tenantId, (tx) => applySnapshotIn(tx, tenantId, snap, actor));
}

/** Comme applySnapshot, dans une transaction déjà dans l'organisation. */
export async function applySnapshotIn(tx: Tx, tenantId: string, snap: Snapshot, actor: Actor): Promise<Account> {
  {
    const before = await accountIn(tx, tenantId, true);
    const suspend = snap.status === "unpaid";
    const reactivate = LIVE.includes(snap.status) && before.suspendedAt !== null;
    const suspendedAt = suspend ? (before.suspendedAt ?? new Date()) : reactivate ? null : before.suspendedAt;
    await tx`UPDATE billing_accounts SET
        provider = ${snap.provider}, plan = ${snap.plan}, status = ${snap.status},
        stripe_subscription_id = ${snap.subscriptionId === undefined ? before.stripeSubscriptionId : snap.subscriptionId},
        current_period_end = ${snap.currentPeriodEnd}, cancel_at_period_end = ${snap.cancelAtPeriodEnd},
        trial_used = ${before.trialUsed || !!snap.trial}, suspended_at = ${suspendedAt},
        billing_interval = ${snap.interval ?? "month"}, updated_at = now()`;
    await tx`UPDATE organizations SET suspended_at = ${suspendedAt} WHERE id = ${tenantId}`;
    const after = await accountIn(tx, tenantId);

    const target = { kind: "subscription", id: snap.subscriptionId ?? tenantId, name: PLANS[snap.plan].name };
    const was = effectivePlan(before).id, now = effectivePlan(after).id;
    if (was !== now || before.plan !== after.plan) {
      await audit.record(tx, tenantId, actor, "subscription.plan_changed", target,
        audit.changed("plan", before.plan, after.plan), audit.changed("effective_plan", was, now));
    }
    if (before.status !== after.status) {
      await audit.record(tx, tenantId, actor, "subscription.status_changed", target, audit.changed("status", before.status, after.status));
    }
    if (!before.suspendedAt && after.suspendedAt) {
      await audit.record(tx, tenantId, actor, "organization.suspended", { kind: "organization", id: tenantId },
        audit.changed("reason", "", "impayé"));
      await notify(tx, tenantId, SUSPENDED, { plan: PLANS[after.plan].name });
    } else if (before.suspendedAt && !after.suspendedAt) {
      await audit.record(tx, tenantId, actor, "organization.reactivated", { kind: "organization", id: tenantId });
      await notify(tx, tenantId, REACTIVATED, { plan: PLANS[after.plan].name });
    }
    return after;
  }
}
