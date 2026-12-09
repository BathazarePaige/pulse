import { sql } from "../db";

// Combien de tentatives de connexion on compte, et pendant combien de temps.
// Le projet Go comptait dans Redis ; ici une table Postgres fait le même travail,
// partagée par toutes les copies de l'application.
const WINDOW_MS = 15 * 60 * 1000;
const MAX_PER_EMAIL = 5;
const MAX_PER_ADDRESS = 20; // un bureau entier peut partager une adresse

async function count(key: string, limit: number): Promise<number> {
  const [row] = await sql<{ count: number; expires_at: Date }[]>`
    INSERT INTO login_attempts (key, count, expires_at)
    VALUES (${key}, 1, now() + ${WINDOW_MS + " milliseconds"}::interval)
    ON CONFLICT (key) DO UPDATE SET
      count = CASE WHEN login_attempts.expires_at < now() THEN 1 ELSE login_attempts.count + 1 END,
      expires_at = CASE WHEN login_attempts.expires_at < now() THEN excluded.expires_at
                        ELSE login_attempts.expires_at END
    RETURNING count, expires_at`;
  if (row.count <= limit) return 0;
  return Math.max(0, row.expires_at.getTime() - Date.now());
}

/** Compte une tentative ; renvoie combien de millisecondes attendre, ou 0. */
export async function attempt(email: string, address: string): Promise<number> {
  const [a, b] = await Promise.all([
    count(`email:${email}`, MAX_PER_EMAIL),
    address ? count(`addr:${address}`, MAX_PER_ADDRESS) : Promise.resolve(0),
  ]);
  return Math.max(a, b);
}

/** Oublie les tentatives sur une adresse email, après une connexion réussie. */
export async function forgive(email: string): Promise<void> {
  await sql`DELETE FROM login_attempts WHERE key = ${"email:" + email}`;
}
