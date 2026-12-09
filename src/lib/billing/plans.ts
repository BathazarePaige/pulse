// Le catalogue : ce que chaque plan coûte et permet. Repris du projet Go
// (internal/billing et internal/entitlements), avec un plan gratuit pour commencer.
// Les prix Stripe sont retrouvés par leur lookup_key (npm run stripe:setup les crée).

export type PlanId = "free" | "starter" | "pro" | "business";
export type Interval = "month" | "year";

export interface Limits {
  monitors: number;
  minIntervalSeconds: number;
  members: number;
  sso: boolean;
  checksPerMonth: number; // le quota de vérifications du mois
  keyRate: number; // requêtes par seconde d'une clé API (et sa réserve, keyBurst)
  keyBurst: number;
  apiRate: number; // requêtes par seconde de toute l'organisation (et apiBurst)
  apiBurst: number;
}

/** Ce que chaque limite s'appelle dans l'API (402, exceptions). */
export const LIMIT_KEYS = {
  monitors: "monitors", minIntervalSeconds: "min_interval_seconds", members: "members", sso: "sso",
  checksPerMonth: "checks_per_month", keyRate: "key_rate", keyBurst: "key_burst", apiRate: "api_rate", apiBurst: "api_burst",
} as const satisfies Record<keyof Limits, string>;

export interface Plan {
  id: PlanId;
  name: string;
  rank: number;
  eur: Record<Interval, number>; // en centimes, TTC hors taxe locale
  xaf: number; // par mois, pour le Mobile Money (entier, pas de centimes)
  limits: Limits;
}

export const PLANS: Record<PlanId, Plan> = {
  free: { id: "free", name: "Gratuit", rank: 0, eur: { month: 0, year: 0 }, xaf: 0,
    limits: { monitors: 3, minIntervalSeconds: 300, members: 2, sso: false, checksPerMonth: 30_000,
      keyRate: 1, keyBurst: 30, apiRate: 2, apiBurst: 60 } },
  starter: { id: "starter", name: "Starter", rank: 1, eur: { month: 900, year: 9000 }, xaf: 5_900,
    limits: { monitors: 5, minIntervalSeconds: 300, members: 3, sso: false, checksPerMonth: 50_000,
      keyRate: 2, keyBurst: 60, apiRate: 4, apiBurst: 120 } },
  pro: { id: "pro", name: "Pro", rank: 2, eur: { month: 2900, year: 29000 }, xaf: 19_000,
    limits: { monitors: 50, minIntervalSeconds: 60, members: 10, sso: false, checksPerMonth: 2_500_000,
      keyRate: 5, keyBurst: 150, apiRate: 10, apiBurst: 300 } },
  business: { id: "business", name: "Business", rank: 3, eur: { month: 9900, year: 99000 }, xaf: 65_000,
    limits: { monitors: 500, minIntervalSeconds: 30, members: 100, sso: true, checksPerMonth: 45_000_000,
      keyRate: 20, keyBurst: 600, apiRate: 40, apiBurst: 1200 } },
};

export const PAID: PlanId[] = ["starter", "pro", "business"];
export const TRIAL_DAYS = 14;

export const isPlan = (p: string): p is PlanId => p in PLANS;
export const lookupKey = (plan: PlanId, interval: Interval) => `pulse_${plan}_${interval}ly`;

/** Le plan d'un prix Stripe, par sa lookup_key. */
export function planOfLookupKey(key: string | null | undefined): { plan: PlanId; interval: Interval } | null {
  const m = /^pulse_(starter|pro|business)_(month|year)ly$/.exec(key ?? "");
  return m ? { plan: m[1] as PlanId, interval: m[2] as Interval } : null;
}

export const eur = (cents: number) =>
  new Intl.NumberFormat("fr-FR", { style: "currency", currency: "EUR", maximumFractionDigits: cents % 100 ? 2 : 0 }).format(cents / 100);
export const xaf = (n: number) => `${new Intl.NumberFormat("fr-FR").format(n)} FCFA`;
