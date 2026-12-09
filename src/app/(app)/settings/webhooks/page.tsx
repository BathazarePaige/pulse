import Link from "next/link";
import { requirePermission } from "@/lib/session";
import { WebhooksManage } from "@/lib/authz";
import { listEndpoints, MAX_ENDPOINTS } from "@/lib/webhooks/endpoints";
import { EVENT_TYPES } from "@/lib/webhooks/events";
import { CreateWebhook } from "./forms";

export default async function WebhooksPage() {
  const s = await requirePermission(WebhooksManage);
  const endpoints = await listEndpoints(s);
  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Webhooks</h1>
        <p className="mt-1 text-sm text-muted">
          Pulse poste un JSON sur vos URL quand un moniteur tombe, revient ou change. Chaque envoi est signé selon{" "}
          <a className="underline" href="https://www.standardwebhooks.com/" rel="noreferrer">Standard Webhooks</a>{" "}
          (en-têtes <code className="font-mono">webhook-id</code>, <code className="font-mono">webhook-timestamp</code>,{" "}
          <code className="font-mono">webhook-signature</code>), et réessayé pendant environ 27 heures en cas d&apos;échec.
        </p>
      </div>
      {endpoints.length > 0 && (
        <section className="card overflow-x-auto">
          <table className="table">
            <thead><tr><th>URL</th><th>Événements</th><th>État</th></tr></thead>
            <tbody>
              {endpoints.map((e) => (
                <tr key={e.id}>
                  <td className="max-w-xs">
                    <Link href={`/settings/webhooks/${e.id}`} className="break-all font-mono text-sm hover:underline">{e.url}</Link>
                    {e.description && <p className="text-xs text-muted">{e.description}</p>}
                  </td>
                  <td className="text-sm">{e.events.length ? e.events.join(", ") : "tous"}</td>
                  <td className="text-sm">
                    {e.enabled
                      ? e.consecutiveFailures > 0
                        ? <span className="text-down">{e.consecutiveFailures} échec{e.consecutiveFailures > 1 ? "s" : ""} de suite</span>
                        : <span className="text-up">Actif</span>
                      : <span className="text-muted">Désactivé</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
      {endpoints.length < MAX_ENDPOINTS
        ? <CreateWebhook events={EVENT_TYPES} />
        : <p className="text-sm text-muted">{MAX_ENDPOINTS} endpoints au plus par organisation.</p>}
    </div>
  );
}
