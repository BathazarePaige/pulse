import { hash, verify } from "@node-rs/argon2";

// argon2id avec les paramètres recommandés par la RFC 9106 (64 MiB, 3 passes,
// 4 fils), comme le paquet password du projet Go. Le format encodé est le même
// ($argon2id$v=19$m=65536,t=3,p=4$sel$clé), donc les hashes Go restent valides.
const PARAMS = { algorithm: 2 /* Argon2id */, memoryCost: 64 * 1024, timeCost: 3, parallelism: 4 };

export const hashPassword = (password: string) => hash(password, PARAMS);

export async function verifyPassword(encoded: string, password: string): Promise<boolean> {
  try {
    return await verify(encoded, password);
  } catch {
    return false; // un hash mal formé ne laisse entrer personne
  }
}

/** Vrai si encoded a été fait avec d'autres paramètres que ceux d'aujourd'hui. */
export function needsRehash(encoded: string): boolean {
  const m = /^\$argon2id\$v=19\$m=(\d+),t=(\d+),p=(\d+)\$/.exec(encoded);
  return !m || +m[1] !== PARAMS.memoryCost || +m[2] !== PARAMS.timeCost || +m[3] !== PARAMS.parallelism;
}

/** Notre seule règle pour un mot de passe : sa longueur. */
export function validPassword(p: string): string | null {
  return p.length < 12 || p.length > 128 ? "le mot de passe doit faire de 12 à 128 caractères" : null;
}

// Un vrai hash d'un mot de passe que personne n'a : une connexion avec une
// adresse inconnue prend autant de temps qu'une autre.
let decoy: Promise<string> | undefined;
export const decoyHash = () => (decoy ??= hashPassword(crypto.randomUUID()));
