import type { Monitor } from "../monitor/monitor";
import type { Check } from "../monitor/store";
import { AppError } from "../errors";

// La forme JSON des objets de l'API, celle de api/openapi.yaml.

export const monitorJSON = (m: Monitor) => ({
  id: m.id,
  name: m.name,
  url: m.url,
  interval_seconds: m.intervalSeconds,
  timeout_seconds: m.timeoutSeconds,
  expected_status: m.expectedStatus,
  paused: m.paused,
  status: m.status,
  checked_at: m.checkedAt?.toISOString() ?? null,
  created_at: m.createdAt.toISOString(),
});

const round = (n: number) => Math.round(n * 1000) / 1000;

export const checkJSON = (c: Check) => ({
  id: c.id,
  started_at: c.startedAt.toISOString(),
  up: c.up,
  status_code: c.statusCode,
  error: c.error || undefined,
  skipped: c.skipped || undefined,
  remote_address: c.remoteAddress || undefined,
  timings_ms: {
    dns: round(c.timings.dns),
    connect: round(c.timings.connect),
    tls: round(c.timings.tls),
    first_byte: round(c.timings.firstByte),
    total: round(c.timings.total),
  },
});

const FIELDS = { name: "string", url: "string", interval_seconds: "number", timeout_seconds: "number",
  expected_status: "number" } as const;

/** Lit les réglages d'un corps JSON. Un champ inconnu est une erreur (additionalProperties: false). */
export function settingsFrom(b: Record<string, unknown>) {
  for (const [k, v] of Object.entries(b)) {
    const want = FIELDS[k as keyof typeof FIELDS];
    if (!want) throw new AppError("invalid", `champ inconnu : ${k}`, k);
    if (typeof v !== want) throw new AppError("invalid", `${k} doit être de type ${want}`, k);
  }
  return {
    name: b.name as string | undefined,
    url: b.url as string | undefined,
    intervalSeconds: b.interval_seconds as number | undefined,
    timeoutSeconds: b.timeout_seconds as number | undefined,
    expectedStatus: b.expected_status as number | undefined,
  };
}
