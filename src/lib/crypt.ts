import { createCipheriv, createDecipheriv, createHash, randomBytes } from "node:crypto";

// Chiffre les secrets qu'on garde en base (TOTP, et plus tard les secrets SSO et
// webhooks) avec AES-256-GCM. La clé vient de ENCRYPTION_KEY : 32 octets en base64
// (openssl rand -base64 32). Format : version (1 octet) | nonce (12) | tag (16) | texte chiffré.

const VERSION = 1;

function key(): Buffer {
  const raw = process.env.ENCRYPTION_KEY;
  if (raw) {
    const k = Buffer.from(raw, "base64");
    if (k.length !== 32) throw new Error("ENCRYPTION_KEY doit faire 32 octets en base64");
    return k;
  }
  if (process.env.NODE_ENV === "production") throw new Error("ENCRYPTION_KEY n'est pas définie");
  return createHash("sha256").update("pulse-dev-only-key").digest(); // développement seulement
}

/** Chiffre plain. aad lie le texte chiffré à son contexte (l'ID de l'utilisateur, par exemple). */
export function seal(plain: string, aad: string): Buffer {
  const nonce = randomBytes(12);
  const c = createCipheriv("aes-256-gcm", key(), nonce);
  c.setAAD(Buffer.from(aad));
  const body = Buffer.concat([c.update(plain, "utf8"), c.final()]);
  return Buffer.concat([Buffer.from([VERSION]), nonce, c.getAuthTag(), body]);
}

export function open(sealed: Buffer, aad: string): string {
  if (sealed[0] !== VERSION) throw new Error("secret chiffré dans un format inconnu");
  const d = createDecipheriv("aes-256-gcm", key(), sealed.subarray(1, 13));
  d.setAAD(Buffer.from(aad));
  d.setAuthTag(sealed.subarray(13, 29));
  return Buffer.concat([d.update(sealed.subarray(29)), d.final()]).toString("utf8");
}
