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

export default async function MonitorPage({ params, searchParams }: PageProps<"/monitors/[id]">) {
  const s = await requireSession();
  const { id } = await params;
  const { cursor } = await searchParams;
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
  const ups = checks.filter((c) => c.up).length;
  const avg = checks.length ? checks.reduce((n, c) => n + c.timings.total, 0) / checks.length : 0;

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
        <div className="card py-4"><dt className="text-sm text-muted">Disponibilité (page)</dt><dd className="font-medium tabular-nums">{checks.length ? `${((ups / checks.length) * 100).toFixed(1)} %` : "—"}</dd></div>
        <div className="card py-4"><dt className="text-sm text-muted">Temps moyen</dt><dd className="font-medium tabular-nums">{checks.length ? ms(avg) : "—"}</dd></div>
        <div className="card py-4"><dt className="text-sm text-muted">Toutes les</dt><dd className="font-medium tabular-nums">{monitor.intervalSeconds} s</dd></div>
      </dl>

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
