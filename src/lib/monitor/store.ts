import { withTenant, type Tx } from "../db";
import * as audit from "../audit/trail";
import { admitCheck, count } from "../billing/usage";
import { mayAddMonitor, mayUseInterval, limitsIn, limitsOf, refuse } from "../billing/entitlements";
import type { Actor } from "../audit/actor";
import { notFound, invalid } from "../errors";
import { newId, isUuid } from "../ids";
import { pageSize, encodeCursor, decodeCursor } from "../paging";
import { validSettings, DEFAULT_INTERVAL, type Monitor, type Settings } from "./monitor";
import { check, type ProbeResult } from "./probe";
import { group } from "../notify/alerts";
import { emit } from "../webhooks/events";
import { countCheck } from "../analytics/report";
import { binOf } from "../analytics/latency";
import { MONITOR_DOWN, MONITOR_UP } from "../notify/kinds";

// Les opérations du service MonitorService (monitors.proto), pour une organisation.

export interface Check {
  id: string;
  monitorId: string;
  startedAt: Date;
  method: string;
  up: boolean;
  skipped: boolean;
  statusCode: number;
  error: string;
  remoteAddress: string;
  timings: { dns: number; connect: number; tls: number; firstByte: number; total: number };
}

const MONITOR_COLS = (tx: Tx) => tx`
  id, name, url, interval_seconds AS "intervalSeconds", timeout_seconds AS "timeoutSeconds",
  expected_status AS "expectedStatus", confirm_after AS "confirmAfter", paused, status, checked_at AS "checkedAt", created_at AS "createdAt"`;

function id(raw: string, field = "id"): string {
  if (!isUuid(raw)) throw invalid(`${field} doit être un UUID`, field);
  return raw;
}

async function one(tx: Tx, monitorId: string): Promise<Monitor> {
  const [m] = await tx<Monitor[]>`SELECT ${MONITOR_COLS(tx)} FROM monitors WHERE id = ${monitorId}`;
  if (!m) throw notFound("pas de moniteur de ce nom");
  return m;
}

/** Un moniteur, tel que les webhooks le décrivent (comme l'API). */
const hook = (m: Monitor) => ({
  id: m.id, name: m.name, url: m.url, interval_seconds: m.intervalSeconds, paused: m.paused, status: m.status,
});

export function createMonitor(tenantId: string, input: Partial<Settings>, actor: Actor, tx?: Tx): Promise<Monitor> {
  const run = async (tx: Tx) => {
    // Sans intervalle demandé, le plus court que permet le plan (au moins le défaut).
    const min = (await limitsIn(tx, tenantId)).minIntervalSeconds;
    const s = validSettings(input.intervalSeconds === undefined ? { ...input, intervalSeconds: Math.max(DEFAULT_INTERVAL, min) } : input);
    await mayAddMonitor(tx, tenantId);
    await mayUseInterval(tx, tenantId, s.intervalSeconds);
    const monitorId = newId();
    const [m] = await tx<Monitor[]>`
      INSERT INTO monitors (id, tenant_id, name, url, interval_seconds, timeout_seconds, expected_status,
                            confirm_after)
      VALUES (${monitorId}, ${tenantId}, ${s.name}, ${s.url}, ${s.intervalSeconds}, ${s.timeoutSeconds},
              ${s.expectedStatus}, ${s.confirmAfter})
      RETURNING ${MONITOR_COLS(tx)}`;
    // Le premier tour tout de suite : un nouveau moniteur a un statut en quelques secondes.
    await tx`INSERT INTO schedule (monitor_id, tenant_id, due_at) VALUES (${monitorId}, ${tenantId}, now())`;
    await audit.record(tx, tenantId, actor, "monitor.created", { kind: "monitor", id: m.id, name: m.name },
      ...diff(null, s));
    await emit(tx, tenantId, "monitor.created", { monitor: hook(m) });
    return m;
  };
  return tx ? run(tx) : withTenant(tenantId, run);
}

export function getMonitor(tenantId: string, monitorId: string): Promise<Monitor> {
  return withTenant(tenantId, (tx) => one(tx, id(monitorId)));
}

export function listMonitors(tenantId: string, opts: { limit?: number; cursor?: string | null } = {}) {
  const size = pageSize(opts.limit);
  const after = decodeCursor(opts.cursor);
  return withTenant(tenantId, async (tx) => {
    const rows = await tx<Monitor[]>`
      SELECT ${MONITOR_COLS(tx)} FROM monitors
      ${after ? tx`WHERE id > ${after}` : tx``}
      ORDER BY id LIMIT ${size + 1}`;
    const more = rows.length > size;
    const monitors = rows.slice(0, size);
    return { monitors, nextCursor: more ? encodeCursor(monitors[monitors.length - 1].id) : undefined };
  });
}

/** Change les réglages envoyés, et seulement eux (comme un PATCH). */
export function updateMonitor(tenantId: string, monitorId: string, changes: Partial<Settings>, actor: Actor): Promise<Monitor> {
  return withTenant(tenantId, async (tx) => {
    const current = await one(tx, id(monitorId));
    const s = validSettings({ ...current, ...stripUndefined(changes) });
    if (s.intervalSeconds !== current.intervalSeconds) await mayUseInterval(tx, tenantId, s.intervalSeconds);
    const [m] = await tx<Monitor[]>`
      UPDATE monitors SET name = ${s.name}, url = ${s.url}, interval_seconds = ${s.intervalSeconds},
        timeout_seconds = ${s.timeoutSeconds}, expected_status = ${s.expectedStatus},
        confirm_after = ${s.confirmAfter}
      WHERE id = ${current.id} RETURNING ${MONITOR_COLS(tx)}`;
    // Un nouvel intervalle compte à partir de maintenant.
    if (s.intervalSeconds !== current.intervalSeconds && !m.paused) {
      await tx`UPDATE schedule SET due_at = least(due_at, now() + ${s.intervalSeconds + " seconds"}::interval)
               WHERE monitor_id = ${m.id}`;
    }
    const d = diff(current, s);
    if (d.length) {
      await audit.record(tx, tenantId, actor, "monitor.changed", { kind: "monitor", id: m.id, name: m.name }, ...d);
      await emit(tx, tenantId, "monitor.updated", { monitor: hook(m), changed: d.map((c) => c.field) });
    }
    return m;
  });
}

function stripUndefined<T extends object>(o: T): Partial<T> {
  return Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined)) as Partial<T>;
}

export function setPaused(tenantId: string, monitorId: string, paused: boolean, actor: Actor): Promise<Monitor> {
  return withTenant(tenantId, async (tx) => {
    const [m] = await tx<Monitor[]>`
      UPDATE monitors SET paused = ${paused} WHERE id = ${id(monitorId)} RETURNING ${MONITOR_COLS(tx)}`;
    if (!m) throw notFound("pas de moniteur de ce nom");
    await audit.record(tx, tenantId, actor, "monitor.changed", { kind: "monitor", id: m.id, name: m.name },
      audit.changed("paused", !paused, paused));
    await emit(tx, tenantId, "monitor.updated", { monitor: hook(m), changed: ["paused"] });
    if (paused) {
      await tx`DELETE FROM schedule WHERE monitor_id = ${m.id}`;
    } else {
      await tx`INSERT INTO schedule (monitor_id, tenant_id, due_at) VALUES (${m.id}, ${tenantId}, now())
               ON CONFLICT (monitor_id) DO NOTHING`;
    }
    return m;
  });
}

export async function deleteMonitor(tenantId: string, monitorId: string, actor: Actor): Promise<void> {
  await withTenant(tenantId, async (tx) => {
    const [m] = await tx<{ id: string; name: string; url: string }[]>`
      DELETE FROM monitors WHERE id = ${id(monitorId)} RETURNING id, name, url`;
    if (!m) throw notFound("pas de moniteur de ce nom");
    await audit.record(tx, tenantId, actor, "monitor.deleted", { kind: "monitor", id: m.id, name: m.name }, audit.changed("url", m.url, ""));
    await emit(tx, tenantId, "monitor.deleted", { monitor: { id: m.id, name: m.name, url: m.url } });
  });
}

const AUDITED: (keyof Settings)[] = ["name", "url", "intervalSeconds", "timeoutSeconds", "expectedStatus", "confirmAfter"];
const FIELD: Record<string, string> = {
  name: "name", url: "url", intervalSeconds: "interval_seconds", timeoutSeconds: "timeout_seconds",
  expectedStatus: "expected_status", confirmAfter: "confirm_after",
};

/** Les réglages qui changent, pour le journal d'audit. */
function diff(before: Partial<Settings> | null, after: Settings) {
  return AUDITED.filter((k) => String(before?.[k] ?? "") !== String(after[k] ?? ""))
    .map((k) => audit.changed(FIELD[k], before?.[k], after[k]));
}

/** Ce qu'on croit d'un moniteur après une vérification. */
export interface State {
  status: "unknown" | "up" | "down";
  failures: number; // vérifications ratées de suite
  failingSince: Date | null; // quand la première a commencé
}

/**
 * Ce que veut dire une vérification. Une vérification réussie veut dire up, tout de
 * suite. Une ratée est comptée, et le moniteur n'est down qu'une fois confirmAfter
 * ratées de suite. Jusque-là il reste comme il était : pas de clignotement.
 */
export function judge(current: State, confirmAfter: number, r: Pick<ProbeResult, "up" | "startedAt">): State {
  if (r.up) return { status: "up", failures: 0, failingSince: null };
  const next: State = { status: current.status, failures: current.failures + 1, failingSince: current.failingSince ?? r.startedAt };
  if (next.failures >= confirmAfter) next.status = "down";
  return next;
}

/**
 * Enregistre ce qu'une visite a trouvé, met l'état du moniteur à jour, et
 * prévient l'équipe quand il tombe (une fois sûr) ou revient. Tout dans la même transaction.
 */
export async function record(tx: Tx, tenantId: string, monitorId: string, r: ProbeResult): Promise<Check> {
  const us = (ms: number) => Math.round(ms * 1000);
  const checkId = newId();
  await tx`
    INSERT INTO check_results (id, tenant_id, monitor_id, started_at, method, up, status_code, error,
      remote_address, dns_us, connect_us, tls_us, first_byte_us, total_us)
    VALUES (${checkId}, ${tenantId}, ${monitorId}, ${r.startedAt}, ${r.method}, ${r.up}, ${r.statusCode},
      ${r.error}, ${r.remoteAddress}, ${us(r.timings.dns)}, ${us(r.timings.connect)}, ${us(r.timings.tls)},
      ${us(r.timings.firstByte)}, ${us(r.timings.total)})`;
  const [m] = await tx<(State & { name: string; url: string; confirmAfter: number; checkedAt: Date | null })[]>`
    SELECT name, url, status, failures, failing_since AS "failingSince", confirm_after AS "confirmAfter",
           checked_at AS "checkedAt"
    FROM monitors WHERE id = ${monitorId} FOR UPDATE`;
  // Un résultat plus ancien que le dernier connu ne change rien à l'état.
  if (m && (m.checkedAt === null || m.checkedAt <= r.startedAt)) {
    const next = judge(m, m.confirmAfter, r);
    await tx`UPDATE monitors SET status = ${next.status}, checked_at = ${r.startedAt}, failures = ${next.failures},
             failing_since = ${next.failingSince} WHERE id = ${monitorId}`;
    // Une première vérification qui trouve tout bien n'est pas une nouvelle, un échec isolé non plus.
    if (next.status === "down" && m.status !== "down") {
      await group(tx, tenantId, MONITOR_DOWN, {
        monitorId, name: m.name, error: r.error, since: next.failingSince!.toISOString(),
      }, r.startedAt);
      await emit(tx, tenantId, "monitor.down", {
        monitor: { id: monitorId, name: m.name, url: m.url }, error: r.error, since: next.failingSince!.toISOString(),
        status_code: r.statusCode || null,
      }, r.startedAt);
    } else if (next.status === "up" && m.status === "down") {
      const since = m.failingSince ?? r.startedAt;
      await group(tx, tenantId, MONITOR_UP, {
        monitorId, name: m.name, downForMs: r.startedAt.getTime() - since.getTime(),
      }, r.startedAt);
      await emit(tx, tenantId, "monitor.up", {
        monitor: { id: monitorId, name: m.name, url: m.url }, since: since.toISOString(),
        down_for_seconds: Math.round((r.startedAt.getTime() - since.getTime()) / 1000),
      }, r.startedAt);
    }
  }
  await count(tx, tenantId, r.startedAt, { up: r.up });
  await countCheck(tx, tenantId, monitorId, r.startedAt, r.up, us(r.timings.total), binOf(r.timings.total));
  return {
    id: checkId, monitorId, startedAt: r.startedAt, method: r.method, up: r.up, skipped: false,
    statusCode: r.statusCode, error: r.error, remoteAddress: r.remoteAddress, timings: r.timings,
  };
}

/** Vérifie un moniteur tout de suite, et garde le résultat. */
export async function runCheck(tenantId: string, monitorId: string): Promise<Check> {
  const m = await getMonitor(tenantId, monitorId);
  const allowed = await withTenant(tenantId, (tx) => admitCheck(tx, tenantId));
  if (!allowed) {
    const { checksPerMonth: quota } = await limitsOf(tenantId);
    throw refuse("checksPerMonth", `le quota de ${quota} vérifications du mois est dépassé`, quota,
      (x) => x.checksPerMonth > quota);
  }
  const r = await check({ url: m.url, timeoutMs: m.timeoutSeconds * 1000, expectStatus: m.expectedStatus });
  return withTenant(tenantId, (tx) => record(tx, tenantId, m.id, r));
}

export function listChecks(
  tenantId: string, monitorId: string, opts: { limit?: number; cursor?: string | null } = {},
) {
  const size = pageSize(opts.limit);
  const before = decodeCursor(opts.cursor);
  return withTenant(tenantId, async (tx) => {
    await one(tx, id(monitorId, "monitor_id"));
    const rows = await tx<
      { id: string; monitor_id: string; started_at: Date; method: string; up: boolean; skipped: boolean;
        status_code: number; error: string; remote_address: string; dns_us: number; connect_us: number;
        tls_us: number; first_byte_us: number; total_us: number }[]
    >`SELECT * FROM check_results WHERE monitor_id = ${monitorId}
      ${before ? tx`AND id < ${before}` : tx``}
      ORDER BY id DESC LIMIT ${size + 1}`;
    const ms = (us: number) => us / 1000;
    const checks: Check[] = rows.slice(0, size).map((c) => ({
      id: c.id, monitorId: c.monitor_id, startedAt: c.started_at, method: c.method, up: c.up,
      skipped: c.skipped, statusCode: c.status_code, error: c.error, remoteAddress: c.remote_address,
      timings: { dns: ms(c.dns_us), connect: ms(c.connect_us), tls: ms(c.tls_us),
        firstByte: ms(c.first_byte_us), total: ms(c.total_us) },
    }));
    const more = rows.length > size;
    return { checks, nextCursor: more ? encodeCursor(checks[checks.length - 1].id) : undefined };
  });
}

/** Les chiffres d'un tableau de bord : combien de moniteurs dans chaque état. */
export function summary(tenantId: string) {
  return withTenant(tenantId, async (tx) => {
    const rows = await tx<{ status: string; paused: boolean; n: number }[]>`
      SELECT status, paused, count(*)::int AS n FROM monitors GROUP BY status, paused`;
    const out = { total: 0, up: 0, down: 0, unknown: 0, paused: 0 };
    for (const r of rows) {
      out.total += r.n;
      if (r.paused) out.paused += r.n;
      else out[r.status as "up" | "down" | "unknown"] += r.n;
    }
    return out;
  });
}
