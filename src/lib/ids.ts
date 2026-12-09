import { v7 } from "uuid";
import { createHash, randomBytes } from "node:crypto";

/** Un UUIDv7 : triable par date, comme uuidv7() côté Go. */
export const newId = (): string => v7();

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const isUuid = (s: string): boolean => UUID_RE.test(s);

const BASE32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

/** 26 caractères base32 aléatoires (130 bits), comme rand.Text() en Go. */
export function randomText(): string {
  const bytes = randomBytes(26);
  let out = "";
  for (const b of bytes) out += BASE32[b & 31];
  return out;
}

/** Ce qu'on garde d'un jeton : son SHA-256. Un jeton aléatoire ne se devine pas. */
export function hashToken(token: string): Buffer {
  return createHash("sha256").update(token).digest();
}

/** Un nouveau jeton à remettre, et son hash à stocker. */
export function newToken(): { token: string; hash: Buffer } {
  const token = randomText();
  return { token, hash: hashToken(token) };
}
