import { createHash } from "node:crypto";
import { withTenant, type Tx } from "../db";
import { AppError } from "../errors";

export class KeyReused extends Error {}
export class KeyInFlight extends Error {}

/**
 * Fait fn une seule fois par clé d'idempotence et par organisation. Une nouvelle
 * tentative avec la même clé et la même requête reçoit la même réponse ; avec une
 * autre requête, une erreur. Les clés valent un jour.
 */
export async function once(
  tenantId: string, key: string | null, request: unknown,
  fn: (tx: Tx) => Promise<{ status: number; body: unknown }>,
): Promise<{ status: number; body: unknown; replayed: boolean }> {
  if (key === null) {
    return withTenant(tenantId, async (tx) => ({ ...(await fn(tx)), replayed: false }));
  }
  if (key.length < 1 || key.length > 255) throw new AppError("invalid", "Idempotency-Key doit faire de 1 à 255 caractères");
  const fingerprint = createHash("sha256").update(JSON.stringify(request)).digest("hex");
  return withTenant(tenantId, async (tx) => {
    await tx`DELETE FROM idempotency_keys WHERE key = ${key} AND created_at < now() - interval '1 day'`;
    // La première requête prend la clé ; une requête simultanée attend son commit ici.
    const taken = await tx`
      INSERT INTO idempotency_keys (tenant_id, key, request) VALUES (${tenantId}, ${key}, ${fingerprint})
      ON CONFLICT DO NOTHING RETURNING key`;
    if (taken.length === 0) {
      const [prev] = await tx<{ request: string; status: number | null; response: unknown }[]>`
        SELECT request, status, response FROM idempotency_keys WHERE key = ${key}`;
      if (prev.request !== fingerprint) throw new KeyReused();
      if (prev.status === null) throw new KeyInFlight();
      return { status: prev.status, body: prev.response, replayed: true };
    }
    const res = await fn(tx);
    await tx`UPDATE idempotency_keys SET status = ${res.status}, response = ${tx.json(res.body as never)}
             WHERE key = ${key}`;
    return { ...res, replayed: false };
  });
}
