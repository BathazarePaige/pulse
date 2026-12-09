import Link from "next/link";
import { requirePermission } from "@/lib/session";
import { WebhooksManage } from "@/lib/authz";
import { listDeliveries, listEndpoints } from "@/lib/webhooks/endpoints";
import { EVENT_TYPES } from "@/lib/webhooks/events";
import { resendWebhookAction } from "@/app/actions/webhooks";
import { EditWebhook, EndpointActions } from "../forms";
import { notFound } from "next/navigation";

const at = (d: Date) => d.toLocaleString("fr-FR", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" }) + " UTC";
const LABEL = { queued: "En cours", sent: "Reçu", failed: "Échec" } as const;
const TONE = { queued: "text-muted", sent: "text-up", failed: "text-down" } as const;

export default async function WebhookPage({ params }: PageProps<"/settings/webhooks/[id]">) {
  const s = await requirePermission(WebhooksManage);
  const { id } = await params;
  const endpoint = (await listEndpoints(s)).find((e) => e.id === id);
  if (!endpoint) notFound();
  const deliveries = await listDeliveries(s, id);
  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <div>
        <Link href="/settings/webhooks" className="text-sm text-muted hover:underline">← Webhooks</Link>
        <h1 className="mt-1 break-all font-mono text-xl font-semibold">{endpoint.url}</h1>
        <p className="mt-1 text-sm text-muted">
          {endpoint.enabled ? "Actif" : `Désactivé${endpoint.disabledReason ? ` : ${endpoint.disabledReason}` : ""}`}
          {endpoint.rotating && " · deux secrets signent pendant la rotation"}
        </p>
      </div>
      <EndpointActions endpoint={endpoint} />
      <section className="card space-y-3">
        <h2 className="font-semibold">Livraisons</h2>
        {deliveries.length === 0 ? <p className="text-sm text-muted">Rien n&apos;est encore parti vers cette URL.</p> : (
          <ul className="divide-y divide-line">
            {deliveries.map((d) => (
              <li key={d.id} className="py-2">
                <details>
                  <summary className="flex cursor-pointer flex-wrap items-center gap-x-3 text-sm">
                    <code className="font-mono">{d.eventType}</code>
                    <span className={TONE[d.status]}>{LABEL[d.status]}{d.responseStatus ? ` (${d.responseStatus})` : ""}</span>
                    <span className="text-muted">{d.attempts} tentative{d.attempts > 1 ? "s" : ""}</span>
                    <span className="ml-auto text-xs text-muted">{at(d.createdAt)}</span>
                  </summary>
                  <div className="mt-2 space-y-2 text-sm">
                    <p className="text-xs text-muted">webhook-id : <code className="font-mono">{d.eventId}</code></p>
                    {d.error && <p className="text-down">{d.error}</p>}
                    <pre className="overflow-x-auto rounded-md bg-background p-2 text-xs">{JSON.stringify(d.payload, null, 2)}</pre>
                    {d.status !== "queued" && (
                      <form action={resendWebhookAction}>
                        <input type="hidden" name="id" value={endpoint.id} />
                        <input type="hidden" name="delivery" value={d.id} />
                        <button className="btn-ghost">Renvoyer</button>
                      </form>
                    )}
                  </div>
                </details>
              </li>
            ))}
          </ul>
        )}
      </section>
      <EditWebhook endpoint={endpoint} events={EVENT_TYPES} />
    </div>
  );
}
