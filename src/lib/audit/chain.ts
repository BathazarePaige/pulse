import { createHash, createPrivateKey, createPublicKey, sign, verify, type KeyObject } from "node:crypto";

// Ce qui fait d'un journal une preuve : comment une entrée est écrite, comment le
// hash de chacune couvre celle d'avant, et comment un point de contrôle est signé.
// L'application écrit avec ces règles, et scripts/audit-verify.mts vérifie avec elles.

export interface Party { kind: string; id: string; name?: string }
export interface Change { field: string; before: string; after: string }

/** Une entrée, telle qu'elle est écrite. L'ordre des clés est fixe. */
export interface Entry {
  seq: number;
  id: string;
  tenant: string;
  time: string;
  action: string;
  actor: Party;
  target: Party;
  changes?: Change[];
  address?: string;
  client?: string;
}

/** Écrit une entrée, une fois. Ces octets sont stockés, hashés et exportés tels quels. */
export function encode(e: Entry): Buffer {
  const fixed: Entry = {
    seq: e.seq, id: e.id, tenant: e.tenant, time: e.time, action: e.action,
    actor: { kind: e.actor.kind, id: e.actor.id, ...(e.actor.name ? { name: e.actor.name } : {}) },
    target: { kind: e.target.kind, id: e.target.id, ...(e.target.name ? { name: e.target.name } : {}) },
    ...(e.changes?.length ? { changes: e.changes.map((c) => ({ field: c.field, before: c.before, after: c.after })) } : {}),
    ...(e.address ? { address: e.address } : {}),
    ...(e.client ? { client: e.client } : {}),
  };
  return Buffer.from(JSON.stringify(fixed));
}

/** Ce que suit la première entrée de chaque chaîne : 32 octets à zéro. */
export const GENESIS = Buffer.alloc(32);

/** Le hash d'une entrée : SHA-256 du hash d'avant, puis des octets de l'entrée. */
export const hashOf = (prev: Buffer, body: Buffer) => createHash("sha256").update(prev).update(body).digest();

/** Une entrée à sa place : une ligne d'export. */
export interface Link { seq: number; prev: string; hash: string; entry: unknown }

export interface Checkpoint {
  tenant: string;
  seq: number;
  hash: string; // hex
  at: string; // RFC 3339
  key_id: string;
  signature: string; // base64
}

/** Ce qui est signé : quelques lignes dans un ordre fixe, une seule façon de l'écrire. */
const message = (c: Omit<Checkpoint, "key_id" | "signature">) =>
  Buffer.from(`pulse audit checkpoint v1\n${c.tenant}\n${c.seq}\n${c.hash}\n${c.at}\n`);

export function signCheckpoint(c: Omit<Checkpoint, "key_id" | "signature">, key: KeyObject, keyId: string): Checkpoint {
  return { ...c, key_id: keyId, signature: sign(null, message(c), key).toString("base64") };
}

export function checkpointValid(c: Checkpoint, keys: Record<string, string>): boolean {
  const pem = keys[c.key_id];
  if (!pem) return false;
  return verify(null, message(c), createPublicKey(pem), Buffer.from(c.signature, "base64"));
}

/** La clé de signature (AUDIT_SIGNING_KEY : graine Ed25519 de 32 octets en base64), et son id. */
export function signingKey(): { key: KeyObject; keyId: string; publicPem: string } {
  const raw = process.env.AUDIT_SIGNING_KEY;
  if (!raw && process.env.NODE_ENV === "production") throw new Error("AUDIT_SIGNING_KEY n'est pas définie");
  const seed = raw ? Buffer.from(raw, "base64") : createHash("sha256").update("pulse-dev-only-audit-key").digest();
  if (seed.length !== 32) throw new Error("AUDIT_SIGNING_KEY doit faire 32 octets en base64");
  // PKCS#8 d'une clé Ed25519 : un en-tête fixe, puis la graine.
  const key = createPrivateKey({
    key: Buffer.concat([Buffer.from("302e020100300506032b657004220420", "hex"), seed]), format: "der", type: "pkcs8",
  });
  const publicPem = createPublicKey(key).export({ type: "spki", format: "pem" }).toString();
  const keyId = createHash("sha256").update(publicPem).digest("hex").slice(0, 16);
  return { key, keyId, publicPem };
}

/** Vérifie une suite de liens dans l'ordre. Renvoie la première cassure, ou null. */
export function walk(links: Link[], checkpoints: Checkpoint[] = [], keys: Record<string, string> = {}):
  { broken: { seq: number; why: string } | null; entries: number; signed: number } {
  let next = links[0]?.seq ?? 1;
  let prev = links[0]?.prev ?? GENESIS.toString("hex");
  const cps = [...checkpoints].sort((a, b) => a.seq - b.seq);
  let signed = 0;
  for (const cp of cps) {
    if (!checkpointValid(cp, keys)) return { broken: { seq: cp.seq, why: "la signature du point de contrôle ne correspond pas" }, entries: 0, signed };
  }
  let n = 0;
  for (const l of links) {
    const body = Buffer.from(JSON.stringify(l.entry));
    if (l.seq > next) return { broken: { seq: next, why: "elle manque" }, entries: n, signed };
    if (l.seq < next) return { broken: { seq: l.seq, why: "elle est là deux fois" }, entries: n, signed };
    if (l.prev !== prev) return { broken: { seq: l.seq, why: "elle ne suit pas l'entrée d'avant" }, entries: n, signed };
    if (hashOf(Buffer.from(l.prev, "hex"), body).toString("hex") !== l.hash) {
      return { broken: { seq: l.seq, why: "ce n'est pas ce qui a été écrit : le hash ne correspond pas" }, entries: n, signed };
    }
    if ((l.entry as Entry).seq !== l.seq) return { broken: { seq: l.seq, why: "elle se dit une autre entrée" }, entries: n, signed };
    while (cps.length && cps[0].seq === l.seq) {
      if (cps[0].hash !== l.hash) return { broken: { seq: l.seq, why: `le point de contrôle du ${cps[0].at} dit autre chose` }, entries: n, signed };
      cps.shift();
      signed++;
    }
    prev = l.hash;
    next = l.seq + 1;
    n++;
  }
  if (cps.length && cps[0].seq >= next) return { broken: { seq: next, why: `elle manque : un point de contrôle a signé l'entrée ${cps[0].seq}` }, entries: n, signed };
  return { broken: null, entries: n, signed };
}
