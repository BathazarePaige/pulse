import { sql } from "../db";
import { limitsOf } from "../billing/entitlements";
import type { KeyCaller } from "../identity/api-keys";

// Les limites de débit de l'API publique : des seaux de jetons dans Postgres, un par
// clé (un script emballé ne mange pas la part des autres) et un par organisation
// (cinquante clés n'ont pas cinquante fois le plan). Port de internal/gateway/limits.go.

interface Limit { rate: number; burst: number }
interface Policy { name: string; key: string; limit: Limit }

/** Une personne dans nos pages : ouvrir une page demande plusieurs choses à la fois. */
const PERSON: Limit = { rate: 20, burst: 100 };

/** Ce que coûte une opération, quand ce n'est pas un jeton. */
export const COSTS: Record<string, number> = {
  "POST /v1/monitors/[monitor_id]/checks": 10, // on visite leur site, tout de suite
  "GET /v1/audit/export": 50, // on lit tout le journal
};

/** Les seaux d'un appelant, selon son plan. */
export async function policiesFor(who: KeyCaller): Promise<Policy[]> {
  if (!who.keyId) return [{ name: "person", key: `person:${who.actor.id}`, limit: PERSON }];
  const l = await limitsOf(who.organizationId);
  return [
    { name: "key", key: `key:${who.keyId}`, limit: { rate: l.keyRate, burst: l.keyBurst } },
    { name: "organization", key: `org:${who.organizationId}`, limit: { rate: l.apiRate, burst: l.apiBurst } },
  ];
}

interface Taken { allowed: boolean; left: number; resetSeconds: number; waitSeconds: number }

/** Prend cost jetons du seau, s'il en a assez. Sinon n'en prend aucun. Le seau est verrouillé le temps du calcul. */
export async function take(key: string, limit: Limit, cost: number): Promise<Taken> {
  const r = await sql.begin(async (tx) => {
    await tx`INSERT INTO rate_buckets (key, tokens, updated_at) VALUES (${key}, ${limit.burst}, now()) ON CONFLICT DO NOTHING`;
    const [b] = await tx<{ tokens: number }[]>`
      SELECT least(${limit.burst}::float8, tokens + extract(epoch FROM now() - updated_at)::float8 * ${limit.rate}::float8) AS tokens
      FROM rate_buckets WHERE key = ${key} FOR UPDATE`;
    const allowed = b.tokens >= cost;
    const tokens = allowed ? b.tokens - cost : b.tokens;
    await tx`UPDATE rate_buckets SET tokens = ${tokens}, updated_at = now() WHERE key = ${key}`;
    return { tokens, allowed };
  });
  const left = Math.floor(r.tokens);
  return {
    allowed: r.allowed,
    left,
    resetSeconds: Math.ceil((limit.burst - r.tokens) / limit.rate),
    waitSeconds: Math.max(1, Math.ceil((cost - r.tokens) / limit.rate)),
  };
}

export interface Admission { ok: boolean; headers: Record<string, string>; refusedBy?: string; wait?: number }

/** Passe la requête dans chacun de ses seaux, et décrit leur état dans les en-têtes. */
export async function admit(who: KeyCaller, operation: string): Promise<Admission> {
  const cost = COSTS[operation] ?? 1;
  const described: string[] = [], left: string[] = [];
  let policies: Policy[];
  try {
    policies = await policiesFor(who);
  } catch (err) {
    // Une API arrêtée parce que son limiteur l'est, c'est pire qu'une API brièvement sans limite.
    console.warn("[ratelimit] limites indisponibles", err);
    return { ok: true, headers: {} };
  }
  for (const p of policies) {
    let t: Taken;
    try {
      t = await take(p.key, p.limit, cost);
    } catch (err) {
      console.warn("[ratelimit] seau indisponible", err);
      return { ok: true, headers: {} };
    }
    described.push(`"${p.name}";q=${p.limit.burst};w=${Math.round(p.limit.burst / p.limit.rate)}`);
    left.push(`"${p.name}";r=${t.left};t=${t.resetSeconds}`);
    const headers = { "RateLimit-Policy": described.join(", "), RateLimit: left.join(", ") };
    if (!t.allowed) return { ok: false, headers: { ...headers, "Retry-After": String(t.waitSeconds) }, refusedBy: p.name, wait: t.waitSeconds };
    if (p === policies[policies.length - 1]) return { ok: true, headers };
  }
  return { ok: true, headers: {} };
}
