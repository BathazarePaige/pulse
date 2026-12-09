// L'histogramme des temps de réponse : des cases fixes (en ms), qui s'additionnent
// d'heure en heure. Les p50/p95 d'une période en sortent, à une case près.
// Les bornes sont aussi dans latency_bin() (migrations/0011_analytics.sql).

export const BOUNDS_MS = [25, 50, 75, 100, 150, 200, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000, 30000];
export const BINS = BOUNDS_MS.length + 1;

/** La case (de 1 à BINS, comme les tableaux Postgres) d'un temps. */
export function binOf(ms: number): number {
  const i = BOUNDS_MS.findIndex((b) => ms < b);
  return (i === -1 ? BOUNDS_MS.length : i) + 1;
}

export const emptyHistogram = () => Array<number>(BINS).fill(0);

/** Le quantile q (0..1) d'un histogramme, interpolé dans sa case. null s'il est vide. */
export function quantile(hist: number[], q: number): number | null {
  const n = hist.reduce((a, b) => a + b, 0);
  if (n === 0) return null;
  const rank = q * n;
  let seen = 0;
  for (let i = 0; i < hist.length; i++) {
    if (hist[i] === 0) continue;
    if (seen + hist[i] >= rank) {
      const lo = i === 0 ? 0 : BOUNDS_MS[i - 1];
      if (i >= BOUNDS_MS.length) return lo; // la dernière case n'a pas de haut : on dit « au moins »
      const hi = BOUNDS_MS[i];
      return lo + ((rank - seen) / hist[i]) * (hi - lo);
    }
    seen += hist[i];
  }
  return BOUNDS_MS[BOUNDS_MS.length - 1];
}
