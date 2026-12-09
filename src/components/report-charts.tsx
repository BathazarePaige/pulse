"use client";

import { useState } from "react";
import type { Point } from "@/lib/analytics/report";

// Deux graphiques, chacun son axe : la disponibilité par créneau (une bande d'état),
// et les temps de réponse p50/p95 (deux lignes). Survol : les valeurs du créneau.
// Couleurs : palette de référence validée (séries 1-2, statuts), voir globals.css.

const W = 720, H = 160, PAD = { l: 48, r: 56, t: 8, b: 22 };
const nf = new Intl.NumberFormat("fr-FR", { maximumFractionDigits: 2 });
const msf = (v: number | null) => (v === null ? "—" : `${Math.round(v)} ms`);
const pct = (v: number | null) => (v === null ? "—" : `${nf.format(v)} %`);

function label(iso: string, bucket: "hour" | "day") {
  const d = new Date(iso);
  return bucket === "hour"
    ? d.toLocaleString("fr-FR", { weekday: "short", hour: "2-digit", minute: "2-digit", timeZone: "UTC" }) + " UTC"
    : d.toLocaleDateString("fr-FR", { day: "numeric", month: "short", timeZone: "UTC" });
}

function tone(u: number | null) {
  if (u === null) return { fill: "var(--line)", word: "pas de vérification" };
  if (u >= 99.9) return { fill: "var(--viz-good)", word: "bon" };
  if (u >= 99) return { fill: "var(--viz-warning)", word: "dégradé" };
  return { fill: "var(--viz-critical)", word: "panne" };
}

/** Tous les créneaux de la période, même vides, pour que le temps reste à l'échelle. */
function slots(points: Point[], from: string, to: string, bucket: "hour" | "day"): Point[] {
  const step = bucket === "hour" ? 3_600_000 : 86_400_000;
  const start = new Date(from);
  if (bucket === "hour") start.setUTCMinutes(0, 0, 0); else start.setUTCHours(0, 0, 0, 0);
  const byT = new Map(points.map((p) => [new Date(p.t).getTime(), p]));
  const out: Point[] = [];
  for (let t = start.getTime(); t < new Date(to).getTime(); t += step) {
    out.push(byT.get(t) ?? { t: new Date(t).toISOString(), checks: 0, uptime: null, avgMs: null, p50Ms: null, p95Ms: null });
  }
  return out;
}

export function ReportCharts({ points, from, to, bucket }: { points: Point[]; from: string; to: string; bucket: "hour" | "day" }) {
  const all = slots(points, from, to, bucket);
  const [hover, setHover] = useState<number | null>(null);
  const n = all.length;
  const iw = W - PAD.l - PAD.r;
  const x = (i: number) => PAD.l + (i + 0.5) * (iw / n);
  const max = Math.max(100, ...all.map((p) => p.p95Ms ?? 0));
  const top = niceCeil(max);
  const y = (v: number) => PAD.t + (H - PAD.t - PAD.b) * (1 - v / top);
  const line = (k: "p50Ms" | "p95Ms") => {
    let d = "", pen = false;
    all.forEach((p, i) => {
      const v = p[k];
      if (v === null) { pen = false; return; }
      d += `${pen ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`;
      pen = true;
    });
    return d;
  };
  const lastWith = (k: "p50Ms" | "p95Ms") => { for (let i = n - 1; i >= 0; i--) if (all[i][k] !== null) return i; return -1; };
  const ticks = [0, top / 2, top];
  const h = hover !== null ? all[hover] : null;
  const onMove = (e: React.PointerEvent<SVGRectElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = Math.floor(((e.clientX - r.left) / r.width) * n);
    setHover(Math.max(0, Math.min(n - 1, i)));
  };
  const cell = iw / n;
  const gap = cell > 6 ? 2 : cell > 3 ? 1 : 0;

  return (
    <div className="viz-root space-y-5">
      <p className="h-5 text-sm tabular-nums text-muted" aria-live="polite">
        {h ? `${label(h.t, bucket)} · disponibilité ${pct(h.uptime)} · p50 ${msf(h.p50Ms)} · p95 ${msf(h.p95Ms)} · ${h.checks} vérifications`
          : "Survolez un graphique pour lire un créneau."}
      </p>

      <figure>
        <figcaption className="mb-1 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
          <span className="font-medium">Disponibilité</span>
          {[["var(--viz-good)", "≥ 99,9 %"], ["var(--viz-warning)", "99 à 99,9 %"], ["var(--viz-critical)", "< 99 %"], ["var(--line)", "aucune vérification"]].map(([c, t]) => (
            <span key={t} className="flex items-center gap-1 text-muted"><span className="inline-block size-2.5 rounded-sm" style={{ background: c }} />{t}</span>
          ))}
        </figcaption>
        <svg viewBox={`0 0 ${W} 40`} className="w-full" role="img" aria-label="Disponibilité par créneau">
          {all.map((p, i) => (
            <rect key={p.t} x={PAD.l + i * cell + gap / 2} y={4} width={Math.max(cell - gap, 0.5)} height={28} rx={Math.min(2, cell / 3)}
              fill={tone(p.uptime).fill} opacity={hover === null || hover === i ? 1 : 0.55}>
              <title>{`${label(p.t, bucket)} : ${pct(p.uptime)} (${tone(p.uptime).word})`}</title>
            </rect>
          ))}
          <rect x={PAD.l} y={0} width={iw} height={40} fill="transparent" onPointerMove={onMove} onPointerLeave={() => setHover(null)} />
        </svg>
      </figure>

      <figure>
        <figcaption className="mb-1 flex flex-wrap items-center gap-x-4 text-sm">
          <span className="font-medium">Temps de réponse</span>
          <span className="flex items-center gap-1 text-muted"><span className="inline-block h-0.5 w-4" style={{ background: "var(--viz-1)" }} />médiane (p50)</span>
          <span className="flex items-center gap-1 text-muted"><span className="inline-block h-0.5 w-4" style={{ background: "var(--viz-2)" }} />p95</span>
        </figcaption>
        <svg viewBox={`0 0 ${W} ${H}`} className="w-full" role="img" aria-label="Temps de réponse p50 et p95 par créneau">
          {ticks.map((t) => (
            <g key={t}>
              <line x1={PAD.l} x2={W - PAD.r} y1={y(t)} y2={y(t)} stroke="var(--line)" strokeWidth={1} />
              <text x={PAD.l - 6} y={y(t) + 4} textAnchor="end" fontSize={11} fill="var(--muted)">{Math.round(t)} ms</text>
            </g>
          ))}
          <text x={PAD.l} y={H - 4} fontSize={11} fill="var(--muted)">{label(all[0]?.t ?? from, bucket)}</text>
          <text x={W - PAD.r} y={H - 4} fontSize={11} textAnchor="end" fill="var(--muted)">{label(all[n - 1]?.t ?? to, bucket)}</text>
          {hover !== null && <line x1={x(hover)} x2={x(hover)} y1={PAD.t} y2={H - PAD.b} stroke="var(--muted)" strokeWidth={1} strokeDasharray="3 3" />}
          {(["p95Ms", "p50Ms"] as const).map((k) => (
            <g key={k}>
              <path d={line(k)} fill="none" stroke={k === "p50Ms" ? "var(--viz-1)" : "var(--viz-2)"} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
              {lastWith(k) >= 0 && (
                <text x={x(lastWith(k)) + 6} y={y(all[lastWith(k)][k]!) + 4} fontSize={11} fill="var(--foreground)">{k === "p50Ms" ? "p50" : "p95"}</text>
              )}
              {hover !== null && all[hover][k] !== null && (
                <circle cx={x(hover)} cy={y(all[hover][k]!)} r={4} fill={k === "p50Ms" ? "var(--viz-1)" : "var(--viz-2)"} stroke="var(--surface)" strokeWidth={2} />
              )}
            </g>
          ))}
          <rect x={PAD.l} y={0} width={iw} height={H} fill="transparent" onPointerMove={onMove} onPointerLeave={() => setHover(null)} />
        </svg>
      </figure>

      <details className="text-sm">
        <summary className="cursor-pointer text-muted">Voir les données</summary>
        <div className="mt-2 max-h-72 overflow-auto">
          <table className="table">
            <thead><tr><th>Créneau</th><th>Vérifications</th><th>Disponibilité</th><th>Moyenne</th><th>p50</th><th>p95</th></tr></thead>
            <tbody>
              {all.filter((p) => p.checks > 0).map((p) => (
                <tr key={p.t} className="tabular-nums">
                  <td>{label(p.t, bucket)}</td><td>{p.checks}</td><td>{pct(p.uptime)}</td><td>{msf(p.avgMs)}</td><td>{msf(p.p50Ms)}</td><td>{msf(p.p95Ms)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </div>
  );
}

function niceCeil(v: number) {
  const p = 10 ** Math.floor(Math.log10(v));
  return [1, 2, 2.5, 5, 10].map((m) => m * p).find((c) => c >= v) ?? v;
}
