import { redirect } from "next/navigation";
import { requireSession } from "@/lib/session";
import { OrganizationManage } from "@/lib/authz";
import { getAccount, effectivePlan } from "@/lib/billing/account";
import { recentInvoices, stripeConfigured } from "@/lib/billing/stripe";
import { PLANS, PAID, TRIAL_DAYS, eur, xaf } from "@/lib/billing/plans";
import { PlanButton, PortalButton, MobileMoneyForm, CheckPaymentButton } from "./forms";
import { listInvoices, MONTHS } from "@/lib/billing/mobile-money";
import { taraConfigured } from "@/lib/billing/tara";
import { dailyUsage, usageSummary, HARD_PERCENT, type UsageSummary } from "@/lib/billing/usage";

const STATUS: Record<string, string> = {
  none: "Pas d'abonnement", trialing: "Essai gratuit", active: "Actif", past_due: "Paiement en retard",
  unpaid: "Impayé", canceled: "Résilié", incomplete: "Paiement à finir", incomplete_expired: "Expiré", paused: "En pause",
};
const day = (d: Date) => d.toLocaleDateString("fr-FR", { day: "numeric", month: "long", year: "numeric" });

export default async function BillingPage({ searchParams }: PageProps<"/billing">) {
  const s = await requireSession();
  if (!s.permissions.includes(OrganizationManage)) redirect("/monitors");
  const { checkout, mm } = await searchParams;
  const [a, invoices, mmInvoices, usage, days] = await Promise.all([
    getAccount(s.organizationId), recentInvoices(s.organizationId).catch(() => []), listInvoices(s.organizationId),
    usageSummary(s.organizationId), dailyUsage(s.organizationId),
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
      <UsageCard u={usage} days={days} />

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

const nf = new Intl.NumberFormat("fr-FR");

function Meter({ label, used, limit, note }: { label: string; used: number; limit: number; note?: string }) {
  const pct = limit > 0 ? Math.min(100, Math.round((used * 100) / limit)) : 100;
  const tone = pct >= 100 ? "bg-down" : pct >= 80 ? "bg-amber-500" : "bg-up";
  return (
    <div>
      <div className="flex justify-between text-sm">
        <span>{label}</span>
        <span className="tabular-nums text-muted">{nf.format(used)} / {nf.format(limit)}</span>
      </div>
      <div className="mt-1 h-2 rounded-full bg-muted/20" role="meter" aria-label={label}
        aria-valuemin={0} aria-valuemax={limit} aria-valuenow={used}>
        <div className={`h-2 rounded-full ${tone}`} style={{ width: `${pct}%` }} />
      </div>
      {note && <p className="mt-1 text-xs text-muted">{note}</p>}
    </div>
  );
}

function UsageCard({ u, days }: { u: UsageSummary; days: { day: string; checks: number; skipped: number }[] }) {
  const max = Math.max(1, ...days.map((d) => d.checks + d.skipped));
  const month = new Date(u.period + "-01T00:00:00Z").toLocaleDateString("fr-FR", { month: "long", year: "numeric", timeZone: "UTC" });
  const note = u.skipped > 0
    ? `${nf.format(u.skipped)} vérifications sautées ce mois-ci, le quota étant dépassé de plus de ${HARD_PERCENT - 100} %. Un plan au-dessus les fait reprendre tout de suite.`
    : u.percent >= 100 ? `Quota atteint. Encore ${HARD_PERCENT - 100} % de marge avant que les vérifications soient sautées.`
    : undefined;
  return (
    <section className="card space-y-4" aria-labelledby="usage-title">
      <h2 id="usage-title" className="font-semibold">Usage de {month}</h2>
      <div className="grid gap-4 sm:grid-cols-3">
        <Meter label="Vérifications" used={u.checks} limit={u.quota} note={note} />
        <Meter label="Moniteurs" used={u.monitors} limit={u.limits.monitors} />
        <Meter label="Membres et invitations" used={u.members} limit={u.limits.members} />
      </div>
      {days.length > 0 && (
        <figure>
          <div className="flex h-24 items-end gap-0.5" aria-hidden>
            {days.map((d) => (
              <div key={d.day} className="flex flex-1 flex-col justify-end" title={`${d.day} : ${nf.format(d.checks)} vérifications`}>
                {d.skipped > 0 && <div className="bg-down/60" style={{ height: `${(d.skipped * 96) / max}px` }} />}
                <div className="rounded-t-sm bg-accent/70" style={{ height: `${(d.checks * 96) / max}px` }} />
              </div>
            ))}
          </div>
          <figcaption className="mt-1 text-xs text-muted">
            Vérifications par jour, 30 derniers jours (max {nf.format(max)} un jour)
          </figcaption>
        </figure>
      )}
    </section>
  );
}
