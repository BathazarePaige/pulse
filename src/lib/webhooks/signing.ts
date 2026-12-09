import { createHmac, randomBytes, timingSafeEqual } from "node:crypto";

// La signature Standard Webhooks (standardwebhooks.com) : HMAC-SHA256 de
// « id.timestamp.corps » avec le secret décodé, en base64, préfixée de v1.
// Les bibliothèques Standard Webhooks (et Svix) la vérifient telles quelles.

export const newSecret = () => "whsec_" + randomBytes(24).toString("base64");

const keyOf = (secret: string) => Buffer.from(secret.replace(/^whsec_/, ""), "base64");

export function sign(secret: string, id: string, timestamp: number, body: string): string {
  return "v1," + createHmac("sha256", keyOf(secret)).update(`${id}.${timestamp}.${body}`).digest("base64");
}

/** Les en-têtes d'un envoi. Plusieurs secrets (pendant une rotation) : plusieurs signatures. */
export function headersFor(secrets: string[], id: string, timestamp: number, body: string): Record<string, string> {
  return {
    "webhook-id": id,
    "webhook-timestamp": String(timestamp),
    "webhook-signature": secrets.map((s) => sign(s, id, timestamp, body)).join(" "),
  };
}

/** Vérifie un envoi comme le ferait un destinataire : signature et fraîcheur (5 minutes). */
export function verify(secret: string, headers: Headers, body: string, now = Date.now()): boolean {
  const id = headers.get("webhook-id"), ts = Number(headers.get("webhook-timestamp")), sigs = headers.get("webhook-signature");
  if (!id || !ts || !sigs || Math.abs(now / 1000 - ts) > 300) return false;
  const want = Buffer.from(sign(secret, id, ts, body));
  return sigs.split(" ").some((s) => {
    const got = Buffer.from(s);
    return got.length === want.length && timingSafeEqual(got, want);
  });
}
