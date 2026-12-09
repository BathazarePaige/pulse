import { withTenant, type Tx } from "../db";
import { invalid, notFound } from "../errors";
import { isUuid } from "../ids";
import { BINS, emptyHistogram, quantile } from "./latency";

// Les rapports : disponibilité, nombre de vérifications, temps moyen, p50 et p95,
// par heure ou par jour, pour un moniteur ou toute l'organisation. Lus dans les
// agrégats horaires, qui survivent à la purge des vérifications brutes.

/** Compte une vérification dans l'agrégat de son heure, dans la transaction du résultat. */
export async function countCheck(tx: Tx, tenantId: string, monitorId: string, at: Date, up: boolean, totalUs: number, bin: number): Promise<void> {
  const hist = emptyHistogram();
  if (up) hist[bin - 1] = 1;
  await tx`
    INSERT INTO check_stats_hourly AS s (tenant_id, monitor_id, hour, checks, up, total_us, latency)
    VALUES (${tenantId}, ${monitorId}, date_trunc('hour', ${at}::timestamptz), 1, ${up ? 1 : 0}, ${up ? totalUs : 0}, ${hist}::int[])
    ON CONFLICT (monitor_id, hour) DO UPDATE SET
      checks = s.checks + 1, up = s.up + excluded.up, total_us = s.total_us + excluded.total_us,
      latency[${bin}::int] = s.latency[${bin}::int] + ${up ? 1 : 0}`;
}

export type Bucket = "hour" | "day";
export const MAX_POINTS = { hour: 24 * 31, day: 400 } as const;

export interface Point {
  t: string; // début du créneau, ISO
  checks: number;
  uptime: number | null; // %, null sans vérification
  avgMs: number | null;
  p50Ms: number | null;
  p95Ms: number | null;
}
export interface Report {
  from: string;
  to: string;
  bucket: Bucket;
  summary: Omit<Point, "t">;
  points: Point[];
}

export interface Range { from: Date; to: Date; bucket: Bucket }

/** Lit from, to, bucket (une requête d'API) ; par défaut les 24 dernières heures par heure. */
export function rangeOf(q: URLSearchParams, now = new Date()): Range {
  const to = q.get("to") ? new Date(q.get("to")!) : now;
  const from = q.get("from") ? new Date(q.get("from")!) : new Date(to.getTime() - 86_400_000);
  if (Number.isNaN(to.getTime())) throw invalid("to n'est pas une date ISO 8601", "to");
  if (Number.isNaN(from.getTime())) throw invalid("from n'est pas une date ISO 8601", "from");
  if (from >= to) throw invalid("from doit précéder to", "from");
  const bucket = (q.get("bucket") ?? (to.getTime() - from.getTime() > 2 * 86_400_000 ? "day" : "hour")) as Bucket;
  if (bucket !== "hour" && bucket !== "day") throw invalid("bucket vaut hour ou day", "bucket");
  const points = (to.getTime() - from.getTime()) / (bucket === "hour" ? 3_600_000 : 86_400_000);
  if (points > MAX_POINTS[bucket]) throw invalid(`${MAX_POINTS[bucket]} créneaux au plus par ${bucket === "hour" ? "heure" : "jour"}`, "from");
  return { from, to, bucket };
}

/** Le rapport d'un moniteur, ou de tous si monitorId est vide. */
export function report(tenantId: string, range: Range, monitorId?: string): Promise<Report> {
  if (monitorId !== undefined && !isUuid(monitorId)) throw notFound("pas de moniteur de ce nom");
  return withTenant(tenantId, async (tx) => {
    if (monitorId) {
      const [m] = await tx`SELECT 1 FROM monitors WHERE id = ${monitorId}`;
      if (!m) throw notFound("pas de moniteur de ce nom");
    }
    const which = monitorId ? tx`AND monitor_id = ${monitorId}` : tx``;
    const unit = range.bucket;
    const rows = await tx<{ t: Date; checks: number; up: number; total_us: string }[]>`
      SELECT date_trunc(${unit}, hour) AS t, sum(checks)::int AS checks, sum(up)::int AS up, sum(total_us) AS total_us
      FROM check_stats_hourly WHERE hour >= date_trunc('hour', ${range.from}::timestamptz) AND hour < ${range.to} ${which}
      GROUP BY 1 ORDER BY 1`;
    const bins = await tx<{ t: Date; i: number; n: number }[]>`
      SELECT date_trunc(${unit}, hour) AS t, u.i::int AS i, sum(u.n)::int AS n
      FROM check_stats_hourly, unnest(latency) WITH ORDINALITY AS u (n, i)
      WHERE hour >= date_trunc('hour', ${range.from}::timestamptz) AND hour < ${range.to} ${which}
      GROUP BY 1, 2 HAVING sum(u.n) > 0`;
    const hists = new Map<number, number[]>();
    const all = emptyHistogram();
    for (const b of bins) {
      const h = hists.get(b.t.getTime()) ?? emptyHistogram();
      h[b.i - 1] += b.n;
      all[b.i - 1] += b.n;
      hists.set(b.t.getTime(), h);
    }
    const point = (checks: number, up: number, totalUs: number, h: number[]): Omit<Point, "t"> => ({
      checks,
      uptime: checks ? (up * 100) / checks : null,
      avgMs: up ? totalUs / up / 1000 : null,
      p50Ms: quantile(h, 0.5),
      p95Ms: quantile(h, 0.95),
    });
    const points = rows.map((r) => ({ t: r.t.toISOString(), ...point(r.checks, r.up, Number(r.total_us), hists.get(r.t.getTime()) ?? emptyHistogram()) }));
    const sum = (k: "checks" | "up") => rows.reduce((n, r) => n + r[k], 0);
    return {
      from: range.from.toISOString(), to: range.to.toISOString(), bucket: range.bucket,
      summary: point(sum("checks"), sum("up"), rows.reduce((n, r) => n + Number(r.total_us), 0), all),
      points,
    };
  });
}

export { BINS };
