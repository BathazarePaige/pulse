import Link from "next/link";
import { notFound } from "next/navigation";
import { requireSession } from "@/lib/session";
import { getMonitor, listChecks } from "@/lib/monitor/store";
import { AppError } from "@/lib/errors";
import { isUuid } from "@/lib/ids";
import { MonitorsWrite } from "@/lib/authz";
import { updateMonitorAction } from "@/app/actions/monitors";
import { MonitorForm } from "@/components/monitor-form";
import { StatusBadge, ago, ms } from "@/components/status";
import { ActionsBar } from "./actions-bar";
import { report } from "@/lib/analytics/report";
import { ReportCharts } from "@/components/report-charts";

const RANGES = {
  "24h": { label: "24 heures", ms: 86_400_000, bucket: "hour" },
  "7d": { label: "7 jours", ms: 7 * 86_400_000, bucket: "hour" },
  "30d": { label: "30 jours", ms: 30 * 86_400_000, bucket: "day" },
} as const;
type RangeKey = keyof typeof RANGES;

export default async function MonitorPage({ params, searchParams }: PageProps<"/monitors/[id]">) {
  const s = await requireSession();
  const { id } = await params;
  const { cursor, range: rawRange } = await searchParams;
  const range: RangeKey = typeof rawRange === "string" && rawRange in RANGES ? (rawRange as RangeKey) : "24h";
  if (!isUuid(id)) notFound();
  let monitor;
  try {
    monitor = await getMonitor(s.organizationId, id);
  } catch (err) {
    if (err instanceof AppError && err.code === "not_found") notFound();
    throw err;
  }
  const { checks, nextCursor } = await listChecks(s.organizationId, id, {
    limit: 30, cursor: typeof cursor === "string" ? cursor : null,
  });
  const canWrite = s.permissions.includes(MonitorsWrite);
  const now = new Date();
  const r = RANGES[range];
  // Les créneaux entiers : la période finit à la fin de l'heure (ou du jour) en cours.
  const end = new Date(now);
  if (r.bucket === "hour") end.setUTCMinutes(60, 0, 0); else end.setUTCHours(24, 0, 0, 0);
  const rep = await report(s.organizationId, { from: new Date(end.getTime() - r.ms), to: end, bucket: r.bucket }, id);

  return (
    <div className="space-y-6">
      <div>
        <Link href="/monitors" className="text-sm text-muted hover:underline">← Moniteurs</Link>
        <div className="mt-2 flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold">{monitor.name}</h1>
          <StatusBadge status={monitor.status} paused={monitor.paused} />
        </div>
        <p className="mt-1 font-mono text-sm text-muted">{monitor.url}</p>
      </div>

      {canWrite && <ActionsBar id={monitor.id} paused={monitor.paused} />}

      <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="card py-4"><dt className="text-sm text-muted">Dernière vérification</dt><dd className="font-medium">{ago(monitor.checkedAt)}</dd></div>
        <div className="card py-4"><dt className="text-sm text-muted">Disponibilité, {r.label}</dt><dd className="font-medium tabular-nums">{rep.summary.uptime === null ? "—" : `${rep.summary.uptime.toFixed(rep.summary.uptime === 100 ? 0 : 2).replace(".", ",")} %`}</dd></div>
        <div className="card py-4"><dt className="text-sm text-muted">Réponse p50 / p95</dt><dd className="font-medium tabular-nums">{rep.summary.p50Ms === null ? "—" : `${ms(rep.summary.p50Ms)} / ${ms(rep.summary.p95Ms!)}`}</dd></div>
        <div className="card py-4"><dt className="text-sm text-muted">Toutes les</dt><dd className="font-medium tabular-nums">{monitor.intervalSeconds} s</dd></div>
      </dl>

      <section className="card space-y-3" aria-labelledby="perf-title">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id="perf-title" className="font-semibold">Disponibilité et temps de réponse</h2>
          <nav className="flex gap-1 text-sm" aria-label="Période">
            {(Object.keys(RANGES) as RangeKey[]).map((k) => (
              <Link key={k} href={`/monitors/${id}?range=${k}`} aria-current={k === range ? "page" : undefined}
                className={`rounded-md px-2.5 py-1 ${k === range ? "bg-accent text-white" : "text-muted hover:bg-background"}`}>
                {RANGES[k].label}
              </Link>
            ))}
          </nav>
        </div>
        <ReportCharts points={rep.points} from={rep.from} to={rep.to} bucket={rep.bucket} />
      </section>

      <section className="card overflow-x-auto">
        <h2 className="mb-3 font-semibold">Vérifications récentes</h2>
        {checks.length === 0 ? (
          <p className="text-sm text-muted">Pas encore de vérification. Le worker passe toutes les {monitor.intervalSeconds} s.</p>
        ) : (
          <table className="table">
            <thead>
              <tr><th>Quand</th><th>Résultat</th><th>Code</th><th>DNS</th><th>Connexion</th><th>TLS</th><th>1er octet</th><th>Total</th></tr>
            </thead>
            <tbody>
              {checks.map((c) => (
                <tr key={c.id}>
                  <td className="whitespace-nowrap text-muted" title={c.startedAt.toISOString()}>{ago(c.startedAt)}</td>
                  <td>
                    <StatusBadge status={c.up ? "up" : "down"} />
                    {c.error && <p className="mt-1 text-xs text-down">{c.error}</p>}
                  </td>
                  <td className="tabular-nums">{c.statusCode || "—"}</td>
                  <td className="tabular-nums">{ms(c.timings.dns)}</td>
                  <td className="tabular-nums">{ms(c.timings.connect)}</td>
                  <td className="tabular-nums">{ms(c.timings.tls)}</td>
                  <td className="tabular-nums">{ms(c.timings.firstByte)}</td>
                  <td className="tabular-nums font-medium">{ms(c.timings.total)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {nextCursor && (
          <div className="pt-3 text-right">
            <Link href={`/monitors/${monitor.id}?cursor=${nextCursor}`} className="btn-ghost">Plus anciennes</Link>
          </div>
        )}
      </section>

      {canWrite && (
        <section className="card">
          <h2 className="mb-3 font-semibold">Réglages</h2>
          <MonitorForm action={updateMonitorAction.bind(null, monitor.id)} values={monitor} submit="Enregistrer" />
        </section>
      )}
    </div>
  );
}
