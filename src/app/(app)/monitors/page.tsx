import Link from "next/link";
import { requireSession } from "@/lib/session";
import { listMonitors, summary } from "@/lib/monitor/store";
import { MonitorsWrite } from "@/lib/authz";
import { StatusBadge, ago } from "@/components/status";

export default async function MonitorsPage({ searchParams }: PageProps<"/monitors">) {
  const s = await requireSession();
  const { cursor } = await searchParams;
  const [page, sum] = await Promise.all([
    listMonitors(s.organizationId, { limit: 50, cursor: typeof cursor === "string" ? cursor : null }),
    summary(s.organizationId),
  ]);
  const canWrite = s.permissions.includes(MonitorsWrite);
  const tiles = [
    { label: "Moniteurs", value: sum.total },
    { label: "Up", value: sum.up, cls: "text-up" },
    { label: "Down", value: sum.down, cls: sum.down ? "text-down" : "" },
    { label: "En pause", value: sum.paused },
  ];

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <h1 className="text-2xl font-semibold">Moniteurs</h1>
        {canWrite && <Link href="/monitors/new" className="btn">Nouveau moniteur</Link>}
      </div>

      <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {tiles.map((t) => (
          <div key={t.label} className="card py-4">
            <dt className="text-sm text-muted">{t.label}</dt>
            <dd className={`text-2xl font-semibold tabular-nums ${t.cls ?? ""}`}>{t.value}</dd>
          </div>
        ))}
      </dl>

      {page.monitors.length === 0 ? (
        <div className="card text-center text-muted">
          Aucun moniteur pour l&apos;instant.{" "}
          {canWrite && <Link href="/monitors/new" className="text-accent hover:underline">Surveillez une première adresse.</Link>}
        </div>
      ) : (
        <div className="card overflow-x-auto p-0 px-5 pt-4">
          <table className="table">
            <thead>
              <tr><th>Nom</th><th>Statut</th><th>Adresse</th><th>Intervalle</th><th>Dernière vérification</th></tr>
            </thead>
            <tbody>
              {page.monitors.map((m) => (
                <tr key={m.id}>
                  <td><Link href={`/monitors/${m.id}`} className="font-medium hover:underline">{m.name}</Link></td>
                  <td><StatusBadge status={m.status} paused={m.paused} /></td>
                  <td className="max-w-64 truncate font-mono text-xs text-muted">{m.url}</td>
                  <td className="tabular-nums">{m.intervalSeconds} s</td>
                  <td className="text-muted">{ago(m.checkedAt)}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {page.nextCursor && (
            <div className="py-3 text-right">
              <Link href={`/monitors?cursor=${page.nextCursor}`} className="btn-ghost">Suivants</Link>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
