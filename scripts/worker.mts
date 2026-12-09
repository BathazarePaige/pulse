// Le worker : les vérifications planifiées, l'envoi des alertes et des webhooks, et le ménage. npm run worker
import { runScheduler } from "../src/lib/monitor/scheduler";
import { runSender } from "../src/lib/notify/sender";
import { runWebhookSender } from "../src/lib/webhooks/sender";
import { runMaintenanceLoop } from "../src/lib/maintenance";
import { sql } from "../src/lib/db";

const ac = new AbortController();
for (const s of ["SIGINT", "SIGTERM"] as const) {
  process.on(s, () => {
    console.info(`[worker] ${s} reçu, on finit les visites en cours`);
    ac.abort();
  });
}

const opts = {
  batch: Number(process.env.WORKER_BATCH ?? 20),
  perTenant: Number(process.env.WORKER_PER_TENANT ?? 5),
  concurrency: Number(process.env.WORKER_CONCURRENCY ?? 50),
  log: (m: string) => console.warn(`[worker] ${m}`),
};
console.info(`[worker] démarré (${JSON.stringify(opts)})`);
await Promise.all([
  runScheduler(opts, ac.signal),
  runSender(ac.signal, opts.log),
  runWebhookSender(ac.signal, opts.log),
  runMaintenanceLoop(ac.signal, (m) => console.info(`[worker] ${m}`)),
]);
await sql.end();
console.info("[worker] arrêté");
