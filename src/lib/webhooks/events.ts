import type { Tx } from "../db";
import { newId } from "../ids";

// Les événements qu'une organisation peut recevoir sur ses webhooks, et leur émission :
// dans la transaction du changement, une livraison par endpoint abonné.

export const EVENT_TYPES = {
  "monitor.down": "Un moniteur tombe (après confirmation)",
  "monitor.up": "Un moniteur revient",
  "monitor.created": "Un moniteur est créé",
  "monitor.updated": "Un moniteur est modifié, mis en pause ou relancé",
  "monitor.deleted": "Un moniteur est supprimé",
  "quota.reached": "80 % ou 100 % du quota de vérifications du mois",
} as const;
export type EventType = keyof typeof EVENT_TYPES | "webhook.test";

export const isEventType = (t: string): t is keyof typeof EVENT_TYPES => Object.hasOwn(EVENT_TYPES, t);

export interface Payload {
  type: EventType;
  timestamp: string;
  data: Record<string, unknown>;
}

/** Met l'événement en file pour chaque endpoint actif qui le veut. Renvoie combien. */
export async function emit(tx: Tx, tenantId: string, type: EventType, data: Record<string, unknown>, at = new Date()): Promise<number> {
  const endpoints = await tx<{ id: string }[]>`
    SELECT id FROM webhook_endpoints
    WHERE enabled AND (cardinality(events) = 0 OR ${type} = ANY (events))`;
  if (endpoints.length === 0) return 0;
  return queue(tx, tenantId, endpoints.map((e) => e.id), { type, timestamp: at.toISOString(), data });
}

/** Une livraison par endpoint, due maintenant, sous le même webhook-id. */
export async function queue(tx: Tx, tenantId: string, endpointIds: string[], payload: Payload): Promise<number> {
  const eventId = `msg_${newId().replace(/-/g, "")}`;
  for (const endpointId of endpointIds) {
    const id = newId();
    await tx`INSERT INTO webhook_deliveries (id, tenant_id, endpoint_id, event_id, event_type, payload)
             VALUES (${id}, ${tenantId}, ${endpointId}, ${eventId}, ${payload.type}, ${tx.json(payload as never)})`;
    await tx`INSERT INTO webhook_sends (delivery_id, tenant_id, due_at) VALUES (${id}, ${tenantId}, now())`;
  }
  return endpointIds.length;
}
