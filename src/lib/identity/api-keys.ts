import { createHash, timingSafeEqual } from "node:crypto";
import { ofSession, type Actor } from "../audit/actor";
import { record, changed } from "../audit/trail";
import { sql, withTenant } from "../db";
import { invalid, notFound } from "../errors";
import { newId, randomText, isUuid } from "../ids";
import { KEY_SCOPES, covers } from "../authz";
import type { Session } from "./auth";

// Une clé ressemble à pulse_<12 caractères>_<26 caractères>. Le début est son
// préfixe : on la retrouve par lui, et on l'affiche dans les listes. Le reste est
// le secret, dont on ne garde que le SHA-256.
const KEY_START = "pulse_";
const ID_LEN = 12;
const SECRET_LEN = 26;

const hashSecret = (s: string) => createHash("sha256").update(s).digest();

export interface ApiKey {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  createdAt: Date;
  expiresAt: Date | null;
  lastUsedAt: Date | null;
}

/** Ce qu'une clé valide dit de son appelant. */
export interface KeyCaller {
  keyId: string;
  organizationId: string;
  permissions: string[];
  actor: Actor; // qui écrit dans le journal d'audit : la clé, ou la personne du cookie
}

export function listKeys(who: Session): Promise<ApiKey[]> {
  return withTenant(who.organizationId, (tx) => tx<ApiKey[]>`
    SELECT id, name, prefix, scopes, created_at AS "createdAt", expires_at AS "expiresAt",
           last_used_at AS "lastUsedAt"
    FROM api_keys WHERE revoked_at IS NULL ORDER BY created_at`);
}

/** Crée une clé. Son secret n'est montré qu'une fois, ici. */
export async function createKey(who: Session, name: string, scopes: string[], expiresInDays?: number) {
  name = name.trim();
  if (name.length < 1 || name.length > 100) throw invalid("le nom doit faire de 1 à 100 caractères", "name");
  scopes = [...new Set(scopes)].sort();
  if (scopes.length === 0) throw invalid("une clé a besoin d'au moins une permission", "scopes");
  for (const s of scopes) {
    if (!(KEY_SCOPES as readonly string[]).includes(s)) throw invalid(`permission inconnue : ${s}`, "scopes");
  }
  // Une clé ne peut pas faire plus que la personne qui la crée.
  if (!covers(who.permissions, scopes)) throw invalid("une clé ne peut pas avoir plus de droits que vous", "scopes");
  const prefix = KEY_START + randomText().slice(0, ID_LEN).toLowerCase();
  const secret = randomText();
  const expiresAt = expiresInDays ? new Date(Date.now() + expiresInDays * 86400_000) : null;
  const id = newId();
  await withTenant(who.organizationId, async (tx) => {
    await tx`INSERT INTO api_keys (id, tenant_id, name, prefix, secret_hash, scopes, created_by, expires_at)
             VALUES (${id}, ${who.organizationId}, ${name}, ${prefix}, ${hashSecret(secret)}, ${scopes},
                     ${who.userId}, ${expiresAt})`;
    await tx`INSERT INTO api_key_prefixes (prefix, tenant_id) VALUES (${prefix}, ${who.organizationId})`;
    await record(tx, who.organizationId, ofSession(who), "api_key.created", { kind: "api_key", id: prefix, name },
      changed("scopes", "", scopes.join(" ")), ...(expiresAt ? [changed("expires_at", "", expiresAt.toISOString())] : []));
  });
  return { id, name, prefix, scopes, expiresAt, secret: `${prefix}_${secret}` };
}

export async function revokeKey(who: Session, id: string) {
  if (!isUuid(id)) throw invalid("id doit être un UUID");
  await withTenant(who.organizationId, async (tx) => {
    const [k] = await tx<{ prefix: string; name: string }[]>`
      UPDATE api_keys SET revoked_at = now() WHERE id = ${id} AND revoked_at IS NULL RETURNING prefix, name`;
    if (!k) throw notFound("pas de clé de ce nom");
    await record(tx, who.organizationId, ofSession(who), "api_key.revoked", { kind: "api_key", id: k.prefix, name: k.name });
  });
}

/** Vérifie une clé présentée dans Authorization: Bearer. Renvoie null si elle ne vaut rien. */
export async function authenticateKey(key: string): Promise<KeyCaller | null> {
  if (!key.startsWith(KEY_START)) return null;
  const rest = key.slice(KEY_START.length);
  const cut = rest.indexOf("_");
  if (cut !== ID_LEN || rest.length - cut - 1 !== SECRET_LEN) return null;
  const prefix = KEY_START + rest.slice(0, cut);
  const secret = rest.slice(cut + 1);

  const [p] = await sql<{ tenant_id: string }[]>`SELECT tenant_id FROM api_key_prefixes WHERE prefix = ${prefix}`;
  if (!p) return null;
  return withTenant(p.tenant_id, async (tx) => {
    const [k] = await tx<{ id: string; name: string; secret_hash: Buffer; scopes: string[] }[]>`
      SELECT id, name, secret_hash, scopes FROM api_keys
      WHERE prefix = ${prefix} AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`;
    if (!k) return null;
    const got = hashSecret(secret);
    if (got.length !== k.secret_hash.length || !timingSafeEqual(got, k.secret_hash)) return null;
    await tx`UPDATE api_keys SET last_used_at = now() WHERE id = ${k.id}
             AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`;
    return {
      keyId: k.id, organizationId: p.tenant_id, permissions: k.scopes,
      actor: { kind: "key", id: prefix, name: k.name } satisfies Actor,
    };
  });
}
