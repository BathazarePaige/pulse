import { sql, withTenant } from "../db";
import { newId } from "../ids";
import { sendMail } from "../mailer";
import { render } from "./templates";
import { MONITOR_DOWN, MONITOR_UP, type Alerts } from "./kinds";

// L'expéditeur : il réclame les livraisons dues, les envoie, et réessaie celles qui
// échouent, de plus en plus tard. Après la dernière tentative, la livraison est en échec.

const BATCH = 20; // livraisons réclamées à la fois
const LEASE_S = 60; // une livraison réclamée et pas finie d'ici là redevient due
const EMAIL_TIMEOUT_MS = 10_000;
export const RETRY_AFTER_S = [10, 30, 120, 600, 1800, 3600];

const KINDS = { monitor_down: MONITOR_DOWN, monitor_up: MONITOR_UP };

/** Réclame et traite un lot. Renvoie combien de livraisons ont été traitées. */
export async function sendDue(log: (m: string) => void = console.warn): Promise<number> {
  const claimed = await sql<{ delivery_id: string; tenant_id: string }[]>`
    UPDATE sends SET due_at = now() + ${LEASE_S + " seconds"}::interval
    WHERE delivery_id IN (
      SELECT delivery_id FROM sends WHERE due_at <= now() ORDER BY due_at LIMIT ${BATCH} FOR UPDATE SKIP LOCKED
    )
    RETURNING delivery_id, tenant_id`;
  await Promise.all(claimed.map((c) => deliver(c.tenant_id, c.delivery_id).catch((e) => log(`livraison ${c.delivery_id} : ${e}`))));
  return claimed.length;
}

async function deliver(tenantId: string, deliveryId: string): Promise<void> {
  const [d] = await withTenant(tenantId, (tx) => tx<
    { user_id: string; notification_id: string; channel: "email" | "inbox"; address: string; attempts: number;
      status: string; kind: keyof typeof KINDS; data: Alerts; open_until: Date | null }[]
  >`SELECT d.user_id, d.notification_id, d.channel, d.address, d.attempts, d.status, n.kind, n.data, n.open_until
    FROM deliveries d JOIN notifications n ON n.id = d.notification_id WHERE d.id = ${deliveryId}`);
  if (!d || d.status !== "queued") {
    await sql`DELETE FROM sends WHERE delivery_id = ${deliveryId}`;
    return;
  }
  // Encore ouverte : d'autres alertes peuvent la rejoindre. On revient quand elle se ferme.
  if (d.open_until && d.open_until > new Date()) {
    await sql`UPDATE sends SET due_at = ${d.open_until} WHERE delivery_id = ${deliveryId}`;
    return;
  }
  const msg = render(KINDS[d.kind], d.data);
  try {
    if (d.channel === "email") {
      await Promise.race([
        sendMail({ to: d.address, ...msg }),
        new Promise((_, reject) => setTimeout(() => reject(new Error("délai dépassé")), EMAIL_TIMEOUT_MS)),
      ]);
    }
    await withTenant(tenantId, async (tx) => {
      if (d.channel === "inbox") {
        await tx`INSERT INTO inbox (id, tenant_id, user_id, notification_id, title, body)
                 VALUES (${newId()}, ${tenantId}, ${d.user_id}, ${d.notification_id}, ${msg.subject}, ${msg.text})`;
      }
      await tx`UPDATE deliveries SET status = 'sent', attempts = attempts + 1, sent_at = now(), error = NULL
               WHERE id = ${deliveryId}`;
      await tx`DELETE FROM sends WHERE delivery_id = ${deliveryId}`;
    });
  } catch (err) {
    const tries = d.attempts + 1;
    const why = String((err as Error)?.message ?? err).slice(0, 500);
    await withTenant(tenantId, async (tx) => {
      if (tries > RETRY_AFTER_S.length) {
        await tx`UPDATE deliveries SET status = 'failed', attempts = ${tries}, error = ${why} WHERE id = ${deliveryId}`;
        await tx`DELETE FROM sends WHERE delivery_id = ${deliveryId}`;
      } else {
        await tx`UPDATE deliveries SET attempts = ${tries}, error = ${why} WHERE id = ${deliveryId}`;
        await tx`UPDATE sends SET due_at = now() + ${RETRY_AFTER_S[tries - 1] + " seconds"}::interval
                 WHERE delivery_id = ${deliveryId}`;
      }
    });
  }
}

/** Tourne jusqu'à ce que signal soit annulé. */
export async function runSender(signal: AbortSignal, log?: (m: string) => void): Promise<void> {
  while (!signal.aborted) {
    const n = await sendDue(log).catch((e) => {
      log?.(`expéditeur : ${e}`);
      return 0;
    });
    if (n === 0) await new Promise((r) => setTimeout(r, 1000));
  }
}
