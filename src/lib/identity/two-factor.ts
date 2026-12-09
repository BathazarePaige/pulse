import { sql } from "../db";
import { AppError, conflict, invalid } from "../errors";
import { hashToken, randomText } from "../ids";
import { seal, open } from "../crypt";
import { newSecret, otpauthUri, stepOf } from "./totp";

// La double authentification d'une personne : l'inscription de son application,
// la confirmation, les codes de secours, et la vérification d'un second facteur.

const RECOVERY_CODES = 10;
const badCode = () => invalid("ce code n'est pas bon", "code");

export interface TwoFactorStatus {
  enabled: boolean;
  recoveryCodesLeft: number;
}

export async function status(userId: string): Promise<TwoFactorStatus> {
  const [r] = await sql<{ enabled: boolean; left: number }[]>`
    SELECT totp_enabled_at IS NOT NULL AS enabled,
           (SELECT count(*)::int FROM recovery_codes WHERE user_id = ${userId}) AS left
    FROM users WHERE id = ${userId}`;
  return { enabled: r.enabled, recoveryCodesLeft: r.left };
}

/** Dix codes à garder, et leurs hashs pour nous. 80 bits aléatoires chacun. */
function newRecoveryCodes(): { codes: string[]; hashes: Buffer[] } {
  const codes = Array.from({ length: RECOVERY_CODES }, () => {
    const t = randomText();
    return `${t.slice(0, 4)}-${t.slice(4, 8)}-${t.slice(8, 12)}-${t.slice(12, 16)}`;
  });
  return { codes, hashes: codes.map(hashToken) };
}

/** Crée un secret pour l'application de la personne. Il ne sert qu'une fois confirmé. */
export async function enroll(userId: string, email: string): Promise<{ secret: string; uri: string }> {
  const [u] = await sql<{ on: boolean }[]>`SELECT totp_enabled_at IS NOT NULL AS on FROM users WHERE id = ${userId}`;
  if (u.on) throw conflict("la double authentification est déjà activée");
  const secret = newSecret();
  await sql`UPDATE users SET totp_secret = ${seal(secret, userId)}, totp_last_step = NULL WHERE id = ${userId}`;
  return { secret, uri: otpauthUri(secret, email) };
}

async function secretOf(userId: string): Promise<{ secret: string | null; on: boolean; lastStep: number | null }> {
  const [u] = await sql<{ totp_secret: Buffer | null; on: boolean; totp_last_step: string | null }[]>`
    SELECT totp_secret, totp_enabled_at IS NOT NULL AS on, totp_last_step FROM users WHERE id = ${userId}`;
  return {
    secret: u?.totp_secret ? open(u.totp_secret, userId) : null,
    on: !!u?.on,
    lastStep: u?.totp_last_step == null ? null : Number(u.totp_last_step),
  };
}

/**
 * Active la double authentification, une fois que l'application a montré qu'elle
 * connaît le secret. Renvoie les codes de secours, cette seule fois.
 */
export async function confirm(userId: string, code: string): Promise<string[]> {
  const { secret, on } = await secretOf(userId);
  if (on) throw conflict("la double authentification est déjà activée");
  if (!secret) throw invalid("commencez par scanner le QR code");
  const step = stepOf(secret, code.trim());
  if (step === null) throw badCode();
  const { codes, hashes } = newRecoveryCodes();
  await sql.begin(async (tx) => {
    await tx`UPDATE users SET totp_enabled_at = now(), totp_last_step = ${step} WHERE id = ${userId}`;
    await tx`DELETE FROM recovery_codes WHERE user_id = ${userId}`;
    for (const h of hashes) await tx`INSERT INTO recovery_codes (user_id, code_hash) VALUES (${userId}, ${h})`;
  });
  return codes;
}

/**
 * Vérifie un second facteur : six chiffres de l'application, ou un code de secours.
 * Un code de l'application ne sert qu'une fois (le pas est retenu), un code de secours aussi.
 */
export async function verify(userId: string, raw: string): Promise<void> {
  const code = raw.trim().toUpperCase().replace(/\s+/g, "");
  if (code.length !== 6) {
    const used = await sql`DELETE FROM recovery_codes WHERE user_id = ${userId} AND code_hash = ${hashToken(code)} RETURNING 1`;
    if (used.length === 0) throw badCode();
    return;
  }
  const { secret, on } = await secretOf(userId);
  if (!on || !secret) throw badCode();
  const step = stepOf(secret, code);
  if (step === null) throw badCode();
  // Le code est juste. Il faut encore que ce soit la première fois qu'on le voit.
  const fresh = await sql`UPDATE users SET totp_last_step = ${step}
    WHERE id = ${userId} AND (totp_last_step IS NULL OR totp_last_step < ${step}) RETURNING 1`;
  if (fresh.length === 0) throw new AppError("invalid", "ce code a déjà servi, attendez le suivant", "code");
}

/** Coupe la double authentification. Il faut un code valide, pas seulement la session. */
export async function disable(userId: string, code: string): Promise<void> {
  await verify(userId, code);
  await sql.begin(async (tx) => {
    await tx`UPDATE users SET totp_secret = NULL, totp_enabled_at = NULL, totp_last_step = NULL WHERE id = ${userId}`;
    await tx`DELETE FROM recovery_codes WHERE user_id = ${userId}`;
  });
}

/** De nouveaux codes de secours, qui remplacent les anciens. Il faut un code valide. */
export async function regenerateRecoveryCodes(userId: string, code: string): Promise<string[]> {
  await verify(userId, code);
  const { codes, hashes } = newRecoveryCodes();
  await sql.begin(async (tx) => {
    await tx`DELETE FROM recovery_codes WHERE user_id = ${userId}`;
    for (const h of hashes) await tx`INSERT INTO recovery_codes (user_id, code_hash) VALUES (${userId}, ${h})`;
  });
  return codes;
}
