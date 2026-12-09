import { sql, withTenant } from "../db";
import { guardedFetch } from "../guarded-fetch";
import * as audit from "../audit/trail";
import { pulse } from "../audit/actor";
import { notify } from "../notify/alerts";
import { WEBHOOK_DISABLED } from "../notify/kinds";
import { secretsOf } from "./endpoints";
import { headersFor } from "./signing";

// L'envoi des webhooks : réclamer les livraisons dues, les poster signées, réessayer
// selon le calendrier de Standard Webhooks, et couper un endpoint qui échoue depuis
// des jours. Même file que les alertes (bail sur due_at, FOR UPDATE SKIP LOCKED).

const BATCH = 20;
const LEASE_S = 60;
/** Après la première tentative : 5 s, 5 min, 30 min, 2 h, 5 h, 10 h, 10 h (environ 27 h en tout). */
export const RETRY_AFTER_S = [5, 300, 1800, 7200, 18000, 36000, 36000];
/** Un endpoint est coupé après DISABLE_AFTER livraisons perdues de suite, en échec depuis DISABLE_DAYS jours. */
export const DISABLE_AFTER = 5;
export const DISABLE_DAYS = 5;
const MAX_ERROR = 500;

export async function sendWebhooksDue(log: (m: string) => void = console.warn): Promise<number> {
  const claimed = await sql<{ delivery_id: string; tenant_id: string }[]>`
    UPDATE webhook_sends SET due_at = now() + ${LEASE_S + " seconds"}::interval
    WHERE delivery_id IN (
      SELECT delivery_id FROM webhook_sends WHERE due_at <= now() ORDER BY due_at LIMIT ${BATCH} FOR UPDATE SKIP LOCKED
    )
    RETURNING delivery_id, tenant_id`;
  await Promise.all(claimed.map((c) => deliver(c.tenant_id, c.delivery_id).catch((e) => log(`webhook ${c.delivery_id} : ${e}`))));
  return claimed.length;
}

type Loaded = {
  endpoint_id: string; event_id: string; event_type: string; payload: unknown; status: string; attempts: number;
  url: string; enabled: boolean; secrets: string[];
};

async function deliver(tenantId: string, deliveryId: string): Promise<void> {
  const d = await withTenant(tenantId, async (tx): Promise<Loaded | null> => {
    const [r] = await tx<Omit<Loaded, "secrets">[]>`
      SELECT d.endpoint_id, d.event_id, d.event_type, d.payload, d.status, d.attempts, e.url, e.enabled
      FROM webhook_deliveries d JOIN webhook_endpoints e ON e.id = d.endpoint_id WHERE d.id = ${deliveryId}`;
    return r ? { ...r, secrets: await secretsOf(tx, r.endpoint_id) } : null;
  });
  if (!d || d.status !== "queued") {
    await sql`DELETE FROM webhook_sends WHERE delivery_id = ${deliveryId}`;
    return;
  }
  if (!d.enabled && d.event_type !== "webhook.test") {
    await finish(tenantId, deliveryId, { status: "failed", attempts: d.attempts, error: "endpoint désactivé : renvoyez-la après l'avoir réactivé" });
    return;
  }

  const body = JSON.stringify(d.payload);
  const timestamp = Math.floor(Date.now() / 1000);
  let status: number | null = null, error: string | null = null;
  try {
    const res = await guardedFetch(d.url, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "user-agent": "Pulse-Webhooks/1.0",
        ...headersFor(d.secrets, d.event_id, timestamp, body),
      },
      body,
    });
    status = res.status;
    if (!res.ok) error = `réponse ${res.status}${(await res.text().catch(() => "")).slice(0, 200).replace(/^(.)/, " : $1")}`;
  } catch (err) {
    error = String((err as Error)?.message ?? err);
  }

  const tries = d.attempts + 1;
  if (!error) {
    await finish(tenantId, deliveryId, { status: "sent", attempts: tries, responseStatus: status }, d.endpoint_id);
  } else if (tries > RETRY_AFTER_S.length || d.event_type === "webhook.test") {
    // Un essai ne se répète pas : on veut la réponse tout de suite, pas dans 5 h.
    await finish(tenantId, deliveryId, { status: "failed", attempts: tries, responseStatus: status, error }, d.event_type === "webhook.test" ? undefined : d.endpoint_id);
  } else {
    await withTenant(tenantId, async (tx) => {
      await tx`UPDATE webhook_deliveries SET attempts = ${tries}, response_status = ${status}, error = ${error!.slice(0, MAX_ERROR)}
               WHERE id = ${deliveryId}`;
      await tx`UPDATE webhook_sends SET due_at = now() + ${RETRY_AFTER_S[tries - 1] + " seconds"}::interval
               WHERE delivery_id = ${deliveryId}`;
    });
  }
}

/** Clôt une livraison ; avec endpointId, tient aussi le compte de ses échecs de suite. */
async function finish(
  tenantId: string, deliveryId: string,
  r: { status: "sent" | "failed"; attempts: number; responseStatus?: number | null; error?: string },
  endpointId?: string,
): Promise<void> {
  await withTenant(tenantId, async (tx) => {
    await tx`UPDATE webhook_deliveries SET status = ${r.status}, attempts = ${r.attempts}, response_status = ${r.responseStatus ?? null},
             error = ${r.error?.slice(0, MAX_ERROR) ?? null}, sent_at = ${r.status === "sent" ? tx`now()` : null}
             WHERE id = ${deliveryId}`;
    await tx`DELETE FROM webhook_sends WHERE delivery_id = ${deliveryId}`;
    if (!endpointId) return;
    if (r.status === "sent") {
      await tx`UPDATE webhook_endpoints SET consecutive_failures = 0, failing_since = NULL WHERE id = ${endpointId}`;
      return;
    }
    const [e] = await tx<{ id: string; url: string; consecutive_failures: number; failing_since: Date; enabled: boolean }[]>`
      UPDATE webhook_endpoints SET consecutive_failures = consecutive_failures + 1, failing_since = coalesce(failing_since, now())
      WHERE id = ${endpointId} RETURNING id, url, consecutive_failures, failing_since, enabled`;
    const days = (Date.now() - e.failing_since.getTime()) / 86_400_000;
    if (e.enabled && e.consecutive_failures >= DISABLE_AFTER && days >= DISABLE_DAYS) {
      await tx`UPDATE webhook_endpoints SET enabled = false, disabled_reason = ${`${e.consecutive_failures} livraisons perdues de suite depuis ${Math.floor(days)} jours`}
               WHERE id = ${endpointId}`;
      await audit.record(tx, tenantId, pulse("webhooks"), "webhook.disabled", { kind: "webhook", id: e.id, name: e.url },
        audit.changed("failures", "", e.consecutive_failures));
      await notify(tx, tenantId, WEBHOOK_DISABLED, { url: e.url, failures: e.consecutive_failures });
    }
  });
}

export async function runWebhookSender(signal: AbortSignal, log?: (m: string) => void): Promise<void> {
  while (!signal.aborted) {
    const n = await sendWebhooksDue(log).catch((e) => {
      log?.(`webhooks : ${e}`);
      return 0;
    });
    if (n === 0) await new Promise((r) => setTimeout(r, 1000));
  }
}
