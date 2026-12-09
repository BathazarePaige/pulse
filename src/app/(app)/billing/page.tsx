import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { OrganizationManage } from "@/lib/authz";
import { getAccount, effectivePlan } from "@/lib/billing/account";
import { recentInvoices, stripeConfigured } from "@/lib/billing/stripe";
import { PLANS, PAID, TRIAL_DAYS, eur, xaf } from "@/lib/billing/plans";
import { PlanButton, PortalButton, MobileMoneyForm, CheckPaymentButton } from "./forms";
import { listInvoices, MONTHS } from "@/lib/billing/mobile-money";
import { taraConfigured } from "@/lib/billing/tara";

const STATUS: Record<string, string> = {
  none: "Pas d'abonnement", trialing: "Essai gratuit", active: "Actif", past_due: "Paiement en retard",
  unpaid: "Impayé", canceled: "Résilié", incomplete: "Paiement à finir", incomplete_expired: "Expiré", paused: "En pause",
};
const day = (d: Date) => d.toLocaleDateString("fr-FR", { day: "numeric", month: "long", year: "numeric" });

export default async function BillingPage({ searchParams }: PageProps<"/billing">) {
  const s = await requireSession();
  if (!s.permissions.includes(OrganizationManage)) redirect("/monitors");
  const { checkout, mm } = await searchParams;
  const [a, invoices, mmInvoices] = await Promise.all([
    getAccount(s.organizationId), recentInvoices(s.organizationId).catch(() => []), listInvoices(s.organizationId),
  ]);
  const mmOn = taraConfigured();
  const plan = effectivePlan(a);
  const live = a.provider === "stripe" && ["trialing", "active", "past_due"].includes(a.status);
  const configured = stripeConfigured();

  return (
    <div className="mx-auto max-w-4xl space-y-6">
      <h1 className="text-2xl font-semibold">Facturation</h1>
      {checkout === "success" && (
        <p role="status" className="rounded-md bg-up/10 px-3 py-2 text-sm text-up">
          Merci ! Stripe confirme le paiement : le plan s&apos;affiche ici dans quelques secondes.
        </p>
      )}
      {a.suspendedAt && (
        <p role="alert" className="rounded-md bg-down/10 px-3 py-2 text-sm text-down">
          Organisation suspendue depuis le {day(a.suspendedAt)} pour impayé : les vérifications sont arrêtées.
          Elles reprennent dès le paiement, depuis le portail.
        </p>
      )}
      <section className="card flex flex-wrap items-center justify-between gap-4">
        <div>
          <p className="text-sm text-muted">Plan actuel</p>
          <p className="text-xl font-semibold">{plan.name}</p>
          <p className="text-sm text-muted">
            {STATUS[a.status] ?? a.status}
            {a.provider === "mobile_money" && a.currentPeriodEnd && ` · payé en Mobile Money jusqu'au ${day(a.currentPeriodEnd)}`}
            {a.currentPeriodEnd && live && (a.cancelAtPeriodEnd
              ? ` · se termine le ${day(a.currentPeriodEnd)}`
              : a.status === "trialing" ? ` · essai jusqu'au ${day(a.currentPeriodEnd)}` : ` · renouvellement le ${day(a.currentPeriodEnd)}`)}
          </p>
          <p className="mt-1 text-xs text-muted">
            {plan.limits.monitors} moniteurs · toutes les {plan.limits.minIntervalSeconds / 60 >= 1 ? `${plan.limits.minIntervalSeconds / 60} min` : `${plan.limits.minIntervalSeconds} s`} au plus
            · {plan.limits.members} membres{plan.limits.sso ? " · SSO" : ""}
          </p>
        </div>
        {a.stripeCustomerId && configured && <PortalButton />}
      </section>

      {!configured && (
        <p className="rounded-md bg-background px-3 py-2 text-sm text-muted">
          La facturation n&apos;est pas configurée sur ce serveur (STRIPE_SECRET_KEY, voir DEPLOY.md).
        </p>
      )}

      {!live && (
        <section className="grid gap-4 md:grid-cols-3">
          {PAID.map((id) => {
            const p = PLANS[id];
            return (
              <div key={id} className="card flex flex-col gap-3">
                <h2 className="text-lg font-semibold">{p.name}</h2>
                <p><span className="text-2xl font-semibold">{eur(p.eur.month)}</span> <span className="text-sm text-muted">/ mois</span></p>
                <p className="text-xs text-muted">ou {eur(p.eur.year)} / an · {xaf(p.xaf)} / mois en Mobile Money</p>
                <ul className="flex-1 space-y-1 text-sm">
                  <li>{p.limits.monitors} moniteurs</li>
                  <li>une vérification toutes les {p.limits.minIntervalSeconds >= 60 ? `${p.limits.minIntervalSeconds / 60} min` : `${p.limits.minIntervalSeconds} s`}</li>
                  <li>{p.limits.members} membres</li>
                  {p.limits.sso && <li>SSO (OpenID Connect)</li>}
                </ul>
                {configured && <PlanButton plan={id} trial={a.trialUsed ? 0 : TRIAL_DAYS} />}
              </div>
            );
          })}
        </section>
      )}

      {mm && (
        <p role="status" className="rounded-md bg-background px-3 py-2 text-sm">
          De retour du paiement Mobile Money : la confirmation arrive en général en moins d&apos;une minute.
          Sinon, utilisez « Vérifier le paiement » ci-dessous.
        </p>
      )}
      {!live && (
        <section className="card space-y-3">
          <div>
            <h2 className="font-semibold">Payer en Mobile Money</h2>
            <p className="text-sm text-muted">
              Orange Money, MTN MoMo, Wave ou carte, par Tara. Pas de prélèvement : vous payez 1 à 12 mois
              d&apos;avance, et vous recevez un rappel avant la fin.
            </p>
          </div>
          {mmOn ? (
            <MobileMoneyForm months={MONTHS}
              plans={PAID.map((id) => ({ id, label: `${PLANS[id].name} · ${xaf(PLANS[id].xaf)} / mois` }))} />
          ) : (
            <p className="text-sm text-muted">Pas encore configuré sur ce serveur (TARA_API_KEY, TARA_BUSINESS_ID).</p>
          )}
        </section>
      )}

      {mmInvoices.length > 0 && (
        <section className="card overflow-x-auto">
          <h2 className="mb-3 font-semibold">Factures Mobile Money</h2>
          <table className="table">
            <thead><tr><th>Numéro</th><th>Date</th><th>Plan</th><th>Montant</th><th>Statut</th><th /></tr></thead>
            <tbody>
              {mmInvoices.map((i) => (
                <tr key={i.id}>
                  <td>{i.number}</td><td>{day(i.createdAt)}</td>
                  <td>{PLANS[i.plan]?.name} · {i.months} mois</td><td>{xaf(i.amountXaf)}</td>
                  <td>{i.status === "paid" ? `Payée${i.paidUntil ? `, jusqu'au ${day(i.paidUntil)}` : ""}` : i.status === "open" ? "À payer" : "Expirée"}</td>
                  <td className="space-x-3">
                    {i.status === "open" && i.paymentUrl && <a href={i.paymentUrl} className="text-accent hover:underline">Payer</a>}
                    {i.status !== "paid" && <CheckPaymentButton invoiceId={i.id} />}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}

      <section className="card overflow-x-auto">
        <h2 className="mb-3 font-semibold">Factures par carte</h2>
        {invoices.length === 0 ? <p className="text-sm text-muted">Aucune facture pour l&apos;instant.</p> : (
          <table className="table">
            <thead><tr><th>Date</th><th>Numéro</th><th>Montant</th><th>Statut</th><th /></tr></thead>
            <tbody>
              {invoices.map((i) => (
                <tr key={i.id}>
                  <td>{day(i.date)}</td><td>{i.number ?? "—"}</td>
                  <td>{new Intl.NumberFormat("fr-FR", { style: "currency", currency: i.currency.toUpperCase() }).format(i.total / 100)}</td>
                  <td>{i.status}</td>
                  <td>{i.url && <a href={i.url} className="text-accent hover:underline" target="_blank" rel="noreferrer">Voir</a>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </div>
  );
}
