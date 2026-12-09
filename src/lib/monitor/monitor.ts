import { invalid } from "../errors";

// Un moniteur : une adresse, et la façon dont une organisation veut la surveiller.
export interface Monitor {
  id: string;
  name: string;
  url: string;
  intervalSeconds: number;
  timeoutSeconds: number;
  expectedStatus: number; // le code qui compte comme « up » ; 0 veut dire n'importe quel 2xx
  confirmAfter: number; // échecs de suite avant de dire « down »
  paused: boolean;
  status: "unknown" | "up" | "down";
  checkedAt: Date | null;
  createdAt: Date;
}

export type Settings = Pick<Monitor, "name" | "url" | "intervalSeconds" | "timeoutSeconds" | "expectedStatus" | "confirmAfter">;

// Les bornes des réglages, les mêmes qu'en Go.
export const DEFAULT_INTERVAL = 60;
export const MIN_INTERVAL = 30;
export const MAX_INTERVAL = 86400;
export const DEFAULT_TIMEOUT = 10;
export const MIN_TIMEOUT = 1;
export const MAX_TIMEOUT = 20;
export const DEFAULT_CONFIRM = 2;
const MAX_URL = 2048;

/** Vérifie les réglages reçus, remplit les valeurs par défaut, et les rend comme on les stocke. */
export function validSettings(input: Partial<Settings>): Settings {
  const name = (input.name ?? "").trim();
  const n = [...name].length;
  if (n < 1 || n > 100) throw invalid("name doit faire de 1 à 100 caractères", "name");

  const raw = input.url ?? "";
  if (raw.length > MAX_URL) throw invalid("url est trop longue", "url");
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    throw invalid("url doit être une adresse comme https://example.com/health", "url");
  }
  if (!u.hostname) throw invalid("url doit être une adresse comme https://example.com/health", "url");
  if (u.protocol !== "http:" && u.protocol !== "https:") {
    throw invalid("url doit commencer par http:// ou https://", "url");
  }
  // Un mot de passe dans une URL finirait dans notre base, et dans chaque journal.
  if (u.username || u.password) throw invalid("url ne doit pas contenir d'identifiant ni de mot de passe", "url");
  u.hash = "";

  const intervalSeconds = input.intervalSeconds || DEFAULT_INTERVAL;
  const timeoutSeconds = input.timeoutSeconds || DEFAULT_TIMEOUT;
  const expectedStatus = input.expectedStatus ?? 0;
  const confirmAfter = input.confirmAfter || DEFAULT_CONFIRM;
  if (!Number.isInteger(intervalSeconds) || intervalSeconds < MIN_INTERVAL || intervalSeconds > MAX_INTERVAL) {
    throw invalid("interval_seconds doit être entre 30 et 86400", "interval_seconds");
  }
  if (!Number.isInteger(timeoutSeconds) || timeoutSeconds < MIN_TIMEOUT || timeoutSeconds > MAX_TIMEOUT) {
    throw invalid("timeout_seconds doit être entre 1 et 20", "timeout_seconds");
  }
  if (!Number.isInteger(expectedStatus) || (expectedStatus !== 0 && (expectedStatus < 100 || expectedStatus > 599))) {
    throw invalid("expected_status doit être un code HTTP, ou 0 pour n'importe quel 2xx", "expected_status");
  }
  if (!Number.isInteger(confirmAfter) || confirmAfter < 1 || confirmAfter > 5) {
    throw invalid("confirm_after doit être entre 1 et 5", "confirm_after");
  }
  return { name, url: u.toString(), intervalSeconds, timeoutSeconds, expectedStatus, confirmAfter };
}
