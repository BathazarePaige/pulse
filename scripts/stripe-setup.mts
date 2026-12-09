// Crée, une fois, les produits et les prix de Pulse dans Stripe, retrouvés ensuite par
// leur lookup_key. Relancer ne crée rien de plus. Un prix changé dans plans.ts donne
// un nouveau prix qui prend la lookup_key (transfer_lookup_key) ; l'ancien reste
// pour les abonnés qui l'ont.
//   STRIPE_SECRET_KEY=sk_test_… npm run stripe:setup
import Stripe from "stripe";
import { PLANS, PAID, lookupKey, type Interval } from "../src/lib/billing/plans";

const key = process.env.STRIPE_SECRET_KEY;
if (!key) {
  console.error("STRIPE_SECRET_KEY manque");
  process.exit(2);
}
const stripe = new Stripe(key);

for (const id of PAID) {
  const plan = PLANS[id];
  const found = await stripe.products.search({ query: `metadata['pulse_plan']:'${id}'` });
  const product = found.data[0] ?? await stripe.products.create({
    name: `Pulse ${plan.name}`,
    metadata: { pulse_plan: id },
    tax_code: "txcd_10103001", // logiciel en tant que service (SaaS), usage professionnel
  });
  for (const interval of ["month", "year"] as Interval[]) {
    const lk = lookupKey(id, interval);
    const [current] = (await stripe.prices.list({ lookup_keys: [lk], active: true, limit: 1 })).data;
    if (current && current.unit_amount === plan.eur[interval] && current.currency === "eur") {
      console.log(`= ${lk} : ${current.id}`);
      continue;
    }
    const price = await stripe.prices.create({
      product: product.id, currency: "eur", unit_amount: plan.eur[interval],
      recurring: { interval }, lookup_key: lk, transfer_lookup_key: true, tax_behavior: "exclusive",
    });
    console.log(`+ ${lk} : ${price.id}`);
  }
}
console.log("Prêt. Dans le dashboard : activez le portail client (changement de plan entre ces produits, résiliation).");
