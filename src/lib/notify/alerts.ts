import type { Tx } from "../db";
import { newId } from "../ids";
import { CHANNELS, type Alert, type Kind, type Topic } from "./kinds";

// Combien de temps les alertes s'attendent. Une alerte attend QUIET qu'une autre la
// rejoigne, et chaque alerte qui la rejoint relance l'attente, jusqu'à MOST après la
// première. Un moniteur down fait un message, et cinquante qui tombent ensemble aussi.
export const QUIET_MS = 20_000;
export const MOST_MS = 120_000;

/**
 * Ajoute une alerte à la notification ouverte de même sorte, ou en ouvre une.
 * Ses livraisons partent quand elle se ferme. Appelé dans la transaction qui
 * enregistre la vérification : l'alerte existe si et seulement si le résultat existe.
 */
export async function group(tx: Tx, tenantId: string, kind: Kind, alert: Alert, at: Date): Promise<void> {
  const [joined] = await tx<{ id: string; open_until: Date }[]>`
    UPDATE notifications
    SET data = jsonb_set(data, '{monitors}', data->'monitors' || ${tx.json([alert] as never)}::jsonb),
        open_until = least(${at}::timestamptz + ${QUIET_MS + " milliseconds"}::interval,
                           created_at + ${MOST_MS + " milliseconds"}::interval)
    WHERE id = (
      SELECT id FROM notifications WHERE kind = ${kind.name} AND open_until > ${at}
      ORDER BY id DESC LIMIT 1 FOR UPDATE
    )
    RETURNING id, open_until`;
  if (joined) {
    await tx`UPDATE sends SET due_at = ${joined.open_until}
             WHERE delivery_id IN (SELECT id FROM deliveries WHERE notification_id = ${joined.id})`;
    return;
  }
  const [org] = await tx<{ name: string }[]>`SELECT name FROM organizations WHERE id = ${tenantId}`;
  const id = newId();
  const closes = new Date(at.getTime() + QUIET_MS);
  await tx`INSERT INTO notifications (id, tenant_id, kind, data, open_until, created_at)
           VALUES (${id}, ${tenantId}, ${kind.name}, ${tx.json({ org: org.name, monitors: [alert] } as never)},
                   ${closes}, ${at})`;
  await fanOut(tx, tenantId, id, kind.topic, closes);
}

/**
 * Une livraison par personne et par canal, pour les membres concernés par le
 * sujet qui ne l'ont pas coupé. L'adresse est figée maintenant.
 */
async function fanOut(tx: Tx, tenantId: string, notificationId: string, topic: Topic, due: Date) {
  const rows = await tx<{ user_id: string; email: string; channel: string }[]>`
    SELECT m.user_id, m.email, c.channel
    FROM members m
    CROSS JOIN unnest(${CHANNELS as unknown as string[]}::text[]) AS c (channel)
    LEFT JOIN preferences p ON p.user_id = m.user_id AND p.topic = ${topic.name} AND p.channel = c.channel
    WHERE m.user_id IS NOT NULL
      AND (${topic.to.length === 0} OR m.role = ANY (${topic.to}::text[]))
      AND (${topic.required} OR coalesce(p.enabled, true))`;
  for (const r of rows) {
    const id = newId();
    await tx`INSERT INTO deliveries (id, tenant_id, notification_id, user_id, channel, address)
             VALUES (${id}, ${tenantId}, ${notificationId}, ${r.user_id}, ${r.channel}, ${r.email})`;
    await tx`INSERT INTO sends (delivery_id, tenant_id, due_at) VALUES (${id}, ${tenantId}, ${due})`;
  }
}

/**
 * Un message qui n'attend personne (facturation, quota, rapport…) : il part tout de
 * suite, à ceux que son sujet concerne. data reçoit le nom de l'organisation.
 * Dans tx : s'il n'y a pas eu de changement, il n'y a pas eu de message.
 */
export async function notify(tx: Tx, tenantId: string, kind: Kind, data: object, at = new Date()): Promise<string> {
  const [org] = await tx<{ name: string }[]>`SELECT name FROM organizations WHERE id = ${tenantId}`;
  const id = newId();
  await tx`INSERT INTO notifications (id, tenant_id, kind, data, created_at)
           VALUES (${id}, ${tenantId}, ${kind.name}, ${tx.json({ ...data, org: org.name } as never)}, ${at})`;
  await fanOut(tx, tenantId, id, kind.topic, at);
  return id;
}
