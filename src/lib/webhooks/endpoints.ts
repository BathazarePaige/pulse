import { withTenant } from "../db";
import { forbidden, invalid, notFound } from "../errors";
import { isUuid, newId } from "../ids";
import { open, seal } from "../crypt";
import { classify } from "../monitor/egress";
import { isIP } from "node:net";
import * as audit from "../audit/trail";
import { ofSession } from "../audit/actor";
import { WebhooksManage } from "../authz";
import type { Session } from "../identity/auth";
import { newSecret } from "./signing";
import { EVENT_TYPES, isEventType, queue } from "./events";

// Les endpoints de webhooks d'une organisation : les créer, les régler, tourner leur
// secret, voir et renvoyer leurs livraisons. Owners et admins.

export const MAX_ENDPOINTS = 10;
export const ROTATION_GRACE_HOURS = 24;

export interface Endpoint {
  id: string;
  url: string;
  description: string;
  events: string[];
  enabled: boolean;
  disabledReason: string | null;
  consecutiveFailures: number;
  rotating: boolean; // l'ancien secret signe encore
  createdAt: Date;
}

export interface Delivery {
  id: string;
  eventId: string;
  eventType: string;
  status: "queued" | "sent" | "failed";
  attempts: number;
  responseStatus: number | null;
  error: string | null;
  createdAt: Date;
  sentAt: Date | null;
  payload: unknown;
}

const aad = (endpointId: string) => `webhook:${endpointId}`;

function must(s: Session) {
  if (!s.permissions.includes(WebhooksManage)) throw forbidden("il faut la permission webhooks:manage");
}

const target = (e: { id: string; url: string }) => ({ kind: "webhook", id: e.id, name: e.url });

function validUrl(raw: string): string {
  let u: URL;
  try {
    u = new URL(raw.trim());
  } catch {
    throw invalid("ce n'est pas une URL", "url");
  }
  const local = process.env.ALLOW_PRIVATE_TARGETS === "1";
  if (u.protocol !== "https:" && !(local && u.protocol === "http:")) throw invalid("l'URL doit être en https", "url");
  if (u.username || u.password) throw invalid("pas d'identifiants dans l'URL : vérifiez plutôt la signature", "url");
  const host = u.hostname.replace(/^\[|\]$/g, "");
  if (isIP(host) && classify(host)) throw invalid("cette adresse n'est pas sur l'internet public", "url");
  if (u.toString().length > 2000) throw invalid("l'URL est trop longue", "url");
  return u.toString();
}

function validEvents(raw: string[]): string[] {
  const events = [...new Set(raw)];
  for (const e of events) if (!isEventType(e)) throw invalid(`événement inconnu : ${e}`, "events");
  return events.sort();
}

type Row = {
  id: string; url: string; description: string; events: string[]; enabled: boolean; disabled_reason: string | null;
  consecutive_failures: number; previous_until: Date | null; created_at: Date;
};
const toEndpoint = (r: Row): Endpoint => ({
  id: r.id, url: r.url, description: r.description, events: r.events, enabled: r.enabled, disabledReason: r.disabled_reason,
  consecutiveFailures: r.consecutive_failures, rotating: !!r.previous_until && r.previous_until > new Date(), createdAt: r.created_at,
});

export function listEndpoints(s: Session): Promise<Endpoint[]> {
  must(s);
  return withTenant(s.organizationId, async (tx) => (await tx<Row[]>`
    SELECT id, url, description, events, enabled, disabled_reason, consecutive_failures, previous_until, created_at
    FROM webhook_endpoints ORDER BY created_at`).map(toEndpoint));
}

export interface EndpointInput { url: string; description?: string; events: string[] }

/** Crée un endpoint. Le secret n'est montré qu'ici (et à chaque rotation). */
export async function createEndpoint(s: Session, input: EndpointInput): Promise<{ endpoint: Endpoint; secret: string }> {
  must(s);
  const url = validUrl(input.url);
  const events = validEvents(input.events);
  const description = (input.description ?? "").trim().slice(0, 200);
  const id = newId();
  const secret = newSecret();
  return withTenant(s.organizationId, async (tx) => {
    const [{ n }] = await tx<{ n: number }[]>`SELECT count(*)::int AS n FROM webhook_endpoints`;
    if (n >= MAX_ENDPOINTS) throw invalid(`${MAX_ENDPOINTS} endpoints au plus par organisation`);
    const [r] = await tx<Row[]>`
      INSERT INTO webhook_endpoints (id, tenant_id, url, description, events, secret_sealed)
      VALUES (${id}, ${s.organizationId}, ${url}, ${description}, ${events}, ${seal(secret, aad(id))})
      RETURNING id, url, description, events, enabled, disabled_reason, consecutive_failures, previous_until, created_at`;
    await audit.record(tx, s.organizationId, ofSession(s), "webhook.created", target(r),
      audit.changed("events", "", events.join(",") || "tous"));
    return { endpoint: toEndpoint(r), secret };
  });
}

async function one(s: Session, endpointId: string) {
  must(s);
  if (!isUuid(endpointId)) throw notFound("pas d'endpoint de ce nom");
  return endpointId;
}

export async function updateEndpoint(s: Session, endpointId: string, input: EndpointInput): Promise<Endpoint> {
  await one(s, endpointId);
  const url = validUrl(input.url);
  const events = validEvents(input.events);
  const description = (input.description ?? "").trim().slice(0, 200);
  return withTenant(s.organizationId, async (tx) => {
    const [before] = await tx<Row[]>`SELECT * FROM webhook_endpoints WHERE id = ${endpointId} FOR UPDATE`;
    if (!before) throw notFound("pas d'endpoint de ce nom");
    const [r] = await tx<Row[]>`
      UPDATE webhook_endpoints SET url = ${url}, description = ${description}, events = ${events} WHERE id = ${endpointId}
      RETURNING id, url, description, events, enabled, disabled_reason, consecutive_failures, previous_until, created_at`;
    const changes = [
      ...(before.url !== url ? [audit.changed("url", before.url, url)] : []),
      ...(before.events.join(",") !== events.join(",") ? [audit.changed("events", before.events.join(",") || "tous", events.join(",") || "tous")] : []),
    ];
    if (changes.length) await audit.record(tx, s.organizationId, ofSession(s), "webhook.changed", target(r), ...changes);
    return toEndpoint(r);
  });
}

/** Active ou désactive. Réactiver remet le compteur d'échecs à zéro. */
export async function setEnabled(s: Session, endpointId: string, enabled: boolean): Promise<void> {
  await one(s, endpointId);
  await withTenant(s.organizationId, async (tx) => {
    const [r] = await tx<{ id: string; url: string }[]>`
      UPDATE webhook_endpoints SET enabled = ${enabled},
        disabled_reason = ${enabled ? null : "désactivé à la main"},
        consecutive_failures = ${enabled ? 0 : tx`consecutive_failures`}, failing_since = ${enabled ? null : tx`failing_since`}
      WHERE id = ${endpointId} AND enabled = ${!enabled} RETURNING id, url`;
    if (r) await audit.record(tx, s.organizationId, ofSession(s), enabled ? "webhook.enabled" : "webhook.disabled", target(r));
  });
}

/** Un nouveau secret ; l'ancien signe encore ROTATION_GRACE_HOURS, le temps de le déployer. */
export async function rotateSecret(s: Session, endpointId: string): Promise<string> {
  await one(s, endpointId);
  const secret = newSecret();
  await withTenant(s.organizationId, async (tx) => {
    const [r] = await tx<{ id: string; url: string }[]>`
      UPDATE webhook_endpoints SET previous_sealed = secret_sealed,
        previous_until = now() + ${ROTATION_GRACE_HOURS + " hours"}::interval, secret_sealed = ${seal(secret, aad(endpointId))}
      WHERE id = ${endpointId} RETURNING id, url`;
    if (!r) throw notFound("pas d'endpoint de ce nom");
    await audit.record(tx, s.organizationId, ofSession(s), "webhook.secret_rotated", target(r));
  });
  return secret;
}

export async function deleteEndpoint(s: Session, endpointId: string): Promise<void> {
  await one(s, endpointId);
  await withTenant(s.organizationId, async (tx) => {
    const [r] = await tx<{ id: string; url: string }[]>`DELETE FROM webhook_endpoints WHERE id = ${endpointId} RETURNING id, url`;
    if (!r) throw notFound("pas d'endpoint de ce nom");
    await audit.record(tx, s.organizationId, ofSession(s), "webhook.deleted", target(r));
  });
}

/** Les secrets qui signent un envoi maintenant : le courant, et l'ancien pendant une rotation. */
export async function secretsOf(tx: import("../db").Tx, endpointId: string): Promise<string[]> {
  const [r] = await tx<{ secret_sealed: Buffer; previous_sealed: Buffer | null; previous_until: Date | null }[]>`
    SELECT secret_sealed, previous_sealed, previous_until FROM webhook_endpoints WHERE id = ${endpointId}`;
  if (!r) return [];
  const out = [open(r.secret_sealed, aad(endpointId))];
  if (r.previous_sealed && r.previous_until && r.previous_until > new Date()) out.push(open(r.previous_sealed, aad(endpointId)));
  return out;
}

export async function listDeliveries(s: Session, endpointId: string, limit = 50): Promise<Delivery[]> {
  await one(s, endpointId);
  const rows = await withTenant(s.organizationId, (tx) => tx<{
    id: string; event_id: string; event_type: string; status: Delivery["status"]; attempts: number; response_status: number | null;
    error: string | null; created_at: Date; sent_at: Date | null; payload: unknown;
  }[]>`SELECT id, event_id, event_type, status, attempts, response_status, error, created_at, sent_at, payload
       FROM webhook_deliveries WHERE endpoint_id = ${endpointId} ORDER BY id DESC LIMIT ${Math.min(Math.max(limit, 1), 100)}`);
  return rows.map((r) => ({
    id: r.id, eventId: r.event_id, eventType: r.event_type, status: r.status, attempts: r.attempts, responseStatus: r.response_status,
    error: r.error, createdAt: r.created_at, sentAt: r.sent_at, payload: r.payload,
  }));
}

/** Renvoie une livraison (en échec, ou déjà reçue) : même webhook-id, nouvelles tentatives. */
export async function resend(s: Session, deliveryId: string): Promise<void> {
  must(s);
  if (!isUuid(deliveryId)) throw notFound("pas de livraison de ce nom");
  await withTenant(s.organizationId, async (tx) => {
    const [d] = await tx<{ id: string }[]>`
      UPDATE webhook_deliveries SET status = 'queued', attempts = 0, error = NULL WHERE id = ${deliveryId} RETURNING id`;
    if (!d) throw notFound("pas de livraison de ce nom");
    await tx`INSERT INTO webhook_sends (delivery_id, tenant_id, due_at) VALUES (${deliveryId}, ${s.organizationId}, now())
             ON CONFLICT (delivery_id) DO UPDATE SET due_at = now()`;
  });
}

/** Un événement webhook.test, pour essayer un endpoint, même désactivé ou filtré. */
export async function sendTest(s: Session, endpointId: string): Promise<void> {
  await one(s, endpointId);
  await withTenant(s.organizationId, async (tx) => {
    const [e] = await tx<{ id: string }[]>`SELECT id FROM webhook_endpoints WHERE id = ${endpointId}`;
    if (!e) throw notFound("pas d'endpoint de ce nom");
    await queue(tx, s.organizationId, [e.id], {
      type: "webhook.test", timestamp: new Date().toISOString(),
      data: { message: "Ceci est un essai depuis Pulse.", organization: s.organizationSlug },
    });
  });
}

export { EVENT_TYPES };
