import { invalid } from "./errors";
import { isUuid } from "./ids";

export const DEFAULT_SIZE = 20;
export const MAX_SIZE = 100;

/** La taille d'une page : 20 par défaut, et une erreur hors de 1 à 100. */
export function pageSize(n: number | undefined): number {
  if (!n) return DEFAULT_SIZE;
  if (!Number.isInteger(n) || n < 1 || n > MAX_SIZE) throw invalid(`limit doit être entre 1 et ${MAX_SIZE}`, "limit");
  return n;
}

// Un curseur opaque : la dernière clé vue, versionnée, en base64url. Les IDs sont
// des UUIDv7, donc l'ordre des IDs est l'ordre de création.
export const encodeCursor = (id: string) => Buffer.from(`1:${id}`).toString("base64url");

export function decodeCursor(c: string | undefined | null): string | null {
  if (!c) return null;
  const raw = Buffer.from(c, "base64url").toString();
  const [v, id] = raw.split(":");
  if (v !== "1" || !id || !isUuid(id)) throw invalid("le curseur n'est pas valide", "cursor");
  return id;
}
