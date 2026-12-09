// Les chiffres de Pulse pour l'équipe : npm run metrics [-- jours] [--json]
import { businessMetrics } from "../src/lib/analytics/business";
import { sql } from "../src/lib/db";

const args = process.argv.slice(2);
const days = Number(args.find((a) => /^\d+$/.test(a)) ?? 30);
const m = await businessMetrics(days);
await sql.end();
if (args.includes("--json")) {
  console.log(JSON.stringify(m, null, 2));
} else {
  const eur = new Intl.NumberFormat("fr-FR", { style: "currency", currency: "EUR" }).format(m.mrrEurCents / 100);
  const xaf = new Intl.NumberFormat("fr-FR").format(m.mrrXaf);
  const pct = (v: number | null) => (v === null ? "—" : `${(v * 100).toFixed(1).replace(".", ",")} %`);
  console.log(`Organisations         ${m.organizations}`);
  console.log(`Abonnés payants       ${m.paying}  (starter ${m.byPlan.starter}, pro ${m.byPlan.pro}, business ${m.byPlan.business})`);
  console.log(`En essai              ${m.trialing}`);
  console.log(`MRR                   ${eur} (Stripe) + ${xaf} FCFA (Mobile Money)`);
  console.log(`Sur ${m.days} jours :`);
  console.log(`  essais finis        ${m.trialsEnded}, convertis ${m.trialsConverted} (${pct(m.trialsEnded ? m.trialsConverted / m.trialsEnded : null)})`);
  console.log(`  churn               ${m.churned} (${pct(m.churnRate)})`);
}
