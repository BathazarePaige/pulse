import { withTenant, type Tx } from "../db";
import { AppError } from "../errors";
import { baseUrl } from "../identity/mail";
import { accountIn, effectivePlan } from "./account";
import { LIMIT_KEYS, PLANS, type Limits, type PlanId } from "./plans";

// Ce que le plan d'une organisation lui permet, exceptions comprises, et le refus
// qui va avec : 402, avec la limite en cause et où passer à un plan au-dessus
// (comme le projet Go : entitlement et upgrade dans le problem+json).

export interface Entitled extends Limits { plan: PlanId }

/** Les limites de l'organisation, dans une transaction déjà chez elle. */
export async function limitsIn(tx: Tx, tenantId: string): Promise<Entitled> {
  const plan = effectivePlan(await accountIn(tx, tenantId));
  const out: Entitled = { ...plan.limits, plan: plan.id };
  const overrides = await tx<{ key: string; value: string }[]>`SELECT key, value FROM entitlement_overrides`;
  for (const o of overrides) {
    const k = (Object.keys(LIMIT_KEYS) as (keyof Limits)[]).find((x) => LIMIT_KEYS[x] === o.key);
    if (!k) continue;
    (out as unknown as Record<string, number | boolean>)[k] = k === "sso" ? Number(o.value) > 0 : Number(o.value);
  }
  return out;
}

export const limitsOf = (tenantId: string) => withTenant(tenantId, (tx) => limitsIn(tx, tenantId));

/** Le plan le moins cher qui lève une limite, pour le dire dans le refus. */
function upgradeFor(test: (l: Limits) => boolean): PlanId | null {
  return (["starter", "pro", "business"] as PlanId[]).find((p) => test(PLANS[p].limits)) ?? null;
}

export function refuse(key: keyof Limits, message: string, limit: number | boolean, test: (l: Limits) => boolean): AppError {
  const upgrade = upgradeFor(test);
  return new AppError("payment_required", message, undefined, undefined, {
    entitlement: LIMIT_KEYS[key],
    limit,
    upgrade: upgrade ? { plan: upgrade, url: `${baseUrl()}/billing` } : null,
  });
}

/** Une organisation peut-elle avoir un moniteur de plus ? (dans la transaction de la création) */
export async function mayAddMonitor(tx: Tx, tenantId: string): Promise<void> {
  const l = await limitsIn(tx, tenantId);
  const [{ n }] = await tx<{ n: number }[]>`SELECT count(*)::int AS n FROM monitors`;
  if (n >= l.monitors) {
    throw refuse("monitors", `votre plan permet ${l.monitors} moniteurs`, l.monitors, (x) => x.monitors > n);
  }
}

export async function mayUseInterval(tx: Tx, tenantId: string, seconds: number): Promise<void> {
  const l = await limitsIn(tx, tenantId);
  if (seconds < l.minIntervalSeconds) {
    throw refuse("minIntervalSeconds", `votre plan vérifie au plus toutes les ${l.minIntervalSeconds} secondes`,
      l.minIntervalSeconds, (x) => x.minIntervalSeconds <= seconds);
  }
}

/** Un membre de plus (invitations en cours comprises) ? */
export async function mayAddMember(tx: Tx, tenantId: string): Promise<void> {
  const l = await limitsIn(tx, tenantId);
  const [{ n }] = await tx<{ n: number }[]>`
    SELECT (SELECT count(*) FROM members)::int + (SELECT count(*) FROM invitations WHERE expires_at > now())::int AS n`;
  if (n >= l.members) {
    throw refuse("members", `votre plan permet ${l.members} membres (invitations en cours comprises)`, l.members, (x) => x.members > n);
  }
}

export async function mayUseSSO(tx: Tx, tenantId: string): Promise<void> {
  const l = await limitsIn(tx, tenantId);
  if (!l.sso) throw refuse("sso", "votre plan n'inclut pas le SSO", false, (x) => x.sso);
}
