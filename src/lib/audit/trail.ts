import { sql, withTenant, type Tx } from "../db";
import { invalid } from "../errors";
import { newId } from "../ids";
import { encode, GENESIS, hashOf, signCheckpoint, signingKey, type Change, type Checkpoint, type Entry, type Link, type Party } from "./chain";
import type { Actor } from "./actor";

export type { Actor } from "./actor";

/** Une modification, avant et après, en texte. */
export const changed = (field: string, before: unknown, after: unknown): Change =>
  ({ field, before: before == null ? "" : String(before), after: after == null ? "" : String(after) });

// Le dernier filet : un champ dont le nom dit secret n'entre jamais dans le journal.
const SECRET = /secret|password|token|hash/i;

/**
 * Écrit une entrée dans le journal de l'organisation, dans tx : elle existe si
 * l'action est validée, et jamais sinon. tx doit être dans l'organisation (withTenant).
 */
export async function record(
  tx: Tx, tenantId: string, actor: Actor, action: string, target: Party, ...changes: Change[]
): Promise<void> {
  for (const c of changes) if (SECRET.test(c.field)) throw new Error(`audit : ${c.field} ressemble à un secret`);
  await tx`INSERT INTO audit_heads (tenant_id, seq, hash) VALUES (${tenantId}, 0, ${GENESIS}) ON CONFLICT DO NOTHING`;
  const [head] = await tx<{ seq: string; hash: Buffer }[]>`
    SELECT seq, hash FROM audit_heads WHERE tenant_id = ${tenantId} FOR UPDATE`;
  const seq = Number(head.seq) + 1;
  const entry: Entry = {
    seq, id: newId(), tenant: tenantId, time: new Date().toISOString(), action,
    actor: { kind: actor.kind, id: actor.id, name: actor.name },
    target, changes, address: actor.address, client: actor.client,
  };
  const body = encode(entry);
  const hash = hashOf(head.hash, body);
  await tx`INSERT INTO audit_entries (tenant_id, seq, id, occurred_at, action, actor_id, target_id, body, prev_hash, hash)
           VALUES (${tenantId}, ${seq}, ${entry.id}, ${entry.time}, ${action}, ${actor.id}, ${target.id}, ${body},
                   ${head.hash}, ${hash})`;
  await tx`UPDATE audit_heads SET seq = ${seq}, hash = ${hash} WHERE tenant_id = ${tenantId}`;
}

/** Comme record, dans sa propre transaction. */
export const recordNow = (tenantId: string, actor: Actor, action: string, target: Party, ...changes: Change[]) =>
  withTenant(tenantId, (tx) => record(tx, tenantId, actor, action, target, ...changes));

export interface ListedEntry extends Entry { hash: string }

const cursorOf = (seq: number) => Buffer.from(`s:${seq}`).toString("base64url");
function seqOf(cursor?: string | null): number | null {
  if (!cursor) return null;
  const m = /^s:(\d+)$/.exec(Buffer.from(cursor, "base64url").toString());
  if (!m) throw invalid("curseur invalide", "cursor");
  return Number(m[1]);
}

/** Les entrées, les plus récentes d'abord, avec filtres et pagination par curseur. */
export function listEntries(tenantId: string, opts: { limit?: number; cursor?: string | null; action?: string; actor?: string } = {}) {
  const size = Math.min(Math.max(Math.trunc(opts.limit ?? 50) || 50, 1), 200);
  const before = seqOf(opts.cursor);
  return withTenant(tenantId, async (tx) => {
    const rows = await tx<{ seq: string; body: Buffer; hash: Buffer }[]>`
      SELECT seq, body, hash FROM audit_entries
      WHERE true
        ${before ? tx`AND seq < ${before}` : tx``}
        ${opts.action ? tx`AND action = ${opts.action}` : tx``}
        ${opts.actor ? tx`AND actor_id = ${opts.actor}` : tx``}
      ORDER BY seq DESC LIMIT ${size + 1}`;
    const entries: ListedEntry[] = rows.slice(0, size).map((r) => ({ ...JSON.parse(r.body.toString()), hash: r.hash.toString("hex") }));
    const more = rows.length > size;
    return { entries, nextCursor: more ? cursorOf(entries[entries.length - 1].seq) : undefined };
  });
}

/** Les actions déjà vues dans l'organisation, pour le filtre de la page. */
export const knownActions = (tenantId: string) =>
  withTenant(tenantId, async (tx) =>
    (await tx<{ action: string }[]>`SELECT DISTINCT action FROM audit_entries ORDER BY action`).map((r) => r.action));

export interface Export {
  format: "pulse-audit-export/v1";
  tenant: string;
  exported_at: string;
  links: Link[];
  checkpoints: Checkpoint[];
  keys: Record<string, string>; // key_id → clé publique PEM
}

/**
 * Tout le journal, vérifiable hors ligne : chaque entrée avec son hash et celui d'avant,
 * nos points de contrôle signés, et la clé publique qui les vérifie. L'export est noté
 * dans le journal lui-même.
 */
export async function exportTrail(tenantId: string, actor: Actor): Promise<Export> {
  return withTenant(tenantId, async (tx) => {
    const rows = await tx<{ seq: string; body: Buffer; prev_hash: Buffer; hash: Buffer }[]>`
      SELECT seq, body, prev_hash, hash FROM audit_entries ORDER BY seq`;
    const cps = await tx<{ seq: string; hash: Buffer; signed_at: Date; key_id: string; signature: Buffer }[]>`
      SELECT seq, hash, signed_at, key_id, signature FROM audit_checkpoints ORDER BY seq`;
    const { keyId, publicPem } = signingKey();
    const out: Export = {
      format: "pulse-audit-export/v1",
      tenant: tenantId,
      exported_at: new Date().toISOString(),
      links: rows.map((r) => ({
        seq: Number(r.seq), prev: r.prev_hash.toString("hex"), hash: r.hash.toString("hex"), entry: JSON.parse(r.body.toString()),
      })),
      checkpoints: cps.map((c) => ({
        tenant: tenantId, seq: Number(c.seq), hash: c.hash.toString("hex"), at: c.signed_at.toISOString(),
        key_id: c.key_id, signature: c.signature.toString("base64"),
      })),
      keys: { [keyId]: publicPem },
    };
    await record(tx, tenantId, actor, "audit.exported", { kind: "audit_trail", id: tenantId },
      changed("entries", "", out.links.length));
    return out;
  });
}

/**
 * Signe la dernière entrée de chaque chaîne qui a avancé depuis son dernier point de
 * contrôle, au plus une fois par jour. Le worker l'appelle chaque heure.
 */
export async function signCheckpoints(minAgeHours = 24): Promise<number> {
  const { key, keyId } = signingKey();
  const heads = await sql<{ tenant_id: string; seq: string; hash: Buffer }[]>`SELECT tenant_id, seq, hash FROM audit_heads WHERE seq > 0`;
  let n = 0;
  for (const h of heads) {
    await withTenant(h.tenant_id, async (tx) => {
      const [last] = await tx<{ seq: string; signed_at: Date }[]>`
        SELECT seq, signed_at FROM audit_checkpoints ORDER BY seq DESC LIMIT 1`;
      if (last && (Number(last.seq) >= Number(h.seq) || Date.now() - last.signed_at.getTime() < minAgeHours * 3600_000)) return;
      // L'heure est arrondie à la milliseconde : c'est ce qu'on stocke, et ce qu'on signe.
      const at = new Date();
      const cp = signCheckpoint({ tenant: h.tenant_id, seq: Number(h.seq), hash: h.hash.toString("hex"), at: at.toISOString() }, key, keyId);
      await tx`INSERT INTO audit_checkpoints (tenant_id, seq, hash, signed_at, key_id, signature)
               VALUES (${h.tenant_id}, ${cp.seq}, ${h.hash}, ${at}, ${keyId}, ${Buffer.from(cp.signature, "base64")})`;
      n++;
    });
  }
  return n;
}
