import { sql, withTenant } from "../db";
import { admitCheck, count } from "../billing/usage";
import { limitsIn } from "../billing/entitlements";
import type { Tx } from "../db";
import { check } from "./probe";
import { record } from "./store";
import type { Monitor } from "./monitor";

// Le planificateur : il réclame les tours dus, les fait vérifier, et remet chaque
// moniteur à son prochain tour. Il remplace le scheduler, la file JetStream et les
// workers prober du projet Go par une seule table et FOR UPDATE SKIP LOCKED :
// plusieurs copies du worker peuvent tourner sans jamais prendre le même tour.

export interface SchedulerOptions {
  batch: number; // combien de tours réclamer à la fois
  perTenant: number; // combien au plus pour une même organisation, par lot (voisins bruyants)
  concurrency: number; // combien de visites en même temps
  log?: (msg: string) => void;
}

interface Turn {
  monitor_id: string;
  tenant_id: string;
}

/** Réclame jusqu'à batch tours dus, au plus perTenant par organisation. */
export async function claim(opts: SchedulerOptions): Promise<Turn[]> {
  return sql<Turn[]>`
    WITH due AS (
      SELECT monitor_id, tenant_id,
             row_number() OVER (PARTITION BY tenant_id ORDER BY due_at) AS rank
      FROM schedule
      WHERE due_at <= now() AND (claimed_until IS NULL OR claimed_until < now())
        -- Une organisation suspendue pour impayé attend : ses tours repartent au paiement.
        AND tenant_id NOT IN (SELECT id FROM organizations WHERE suspended_at IS NOT NULL)
    ), picked AS (
      SELECT s.monitor_id FROM schedule s JOIN due d USING (monitor_id)
      WHERE d.rank <= ${opts.perTenant}
      ORDER BY s.due_at LIMIT ${opts.batch}
      FOR UPDATE OF s SKIP LOCKED
    )
    UPDATE schedule s SET claimed_until = now() + interval '60 seconds'
    FROM picked WHERE s.monitor_id = picked.monitor_id
    RETURNING s.monitor_id, s.tenant_id`;
}

/** Fait un tour : vérifie le moniteur, garde le résultat, et planifie le suivant. */
export async function runTurn(turn: Turn): Promise<void> {
  const [m] = await withTenant(turn.tenant_id, (tx) => tx<Monitor[]>`
    SELECT id, url, paused, interval_seconds AS "intervalSeconds", timeout_seconds AS "timeoutSeconds",
           expected_status AS "expectedStatus" FROM monitors WHERE id = ${turn.monitor_id}`);
  if (!m || m.paused) {
    await sql`DELETE FROM schedule WHERE monitor_id = ${turn.monitor_id}`;
    return;
  }
  // Le quota du mois, et l'intervalle que permet le plan (il a pu baisser depuis le réglage).
  const { allowed, minInterval } = await withTenant(turn.tenant_id, async (tx) => ({
    allowed: await admitCheck(tx, turn.tenant_id),
    minInterval: (await limitsIn(tx, turn.tenant_id)).minIntervalSeconds,
  }));
  const interval = Math.max(m.intervalSeconds, minInterval);
  const next = (tx: Tx) => tx`UPDATE schedule SET claimed_until = NULL,
               due_at = greatest(due_at + ${interval + " seconds"}::interval, now())
             WHERE monitor_id = ${m.id}`;
  if (!allowed) {
    // Au-delà du quota : on saute, on le compte, et on repasse au tour suivant.
    await withTenant(turn.tenant_id, async (tx) => {
      await count(tx, turn.tenant_id, new Date(), "skipped");
      await next(tx);
    });
    return;
  }
  const r = await check({ url: m.url, timeoutMs: m.timeoutSeconds * 1000, expectStatus: m.expectedStatus });
  await withTenant(turn.tenant_id, async (tx) => {
    await record(tx, turn.tenant_id, m.id, r);
    // Le prochain tour part de l'heure prévue, pas de la fin de celui-ci : pas de dérive.
    await next(tx);
  });
}

/** Tourne jusqu'à ce que signal soit annulé. */
export async function runScheduler(opts: SchedulerOptions, signal: AbortSignal): Promise<void> {
  const inFlight = new Set<Promise<void>>();
  while (!signal.aborted) {
    const room = opts.concurrency - inFlight.size;
    const turns = room > 0 ? await claim({ ...opts, batch: Math.min(opts.batch, room) }) : [];
    for (const t of turns) {
      const p = runTurn(t)
        .catch((err) => opts.log?.(`tour ${t.monitor_id} en échec : ${err}`))
        .finally(() => inFlight.delete(p));
      inFlight.add(p);
    }
    if (turns.length === 0) await new Promise((r) => setTimeout(r, 1000));
  }
  // Un arrêt laisse finir les visites en cours.
  await Promise.allSettled(inFlight);
}
