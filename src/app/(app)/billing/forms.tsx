"use client";

import { useActionState, useState } from "react";
import { subscribeAction, portalAction, mobileMoneyAction, checkMobileMoneyAction } from "@/app/actions/billing";
import { Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";

export function PlanButton({ plan, trial }: { plan: string; trial: number }) {
  const [state, action] = useActionState(subscribeAction, {} as FormState);
  const [interval, setPeriod] = useState("month");
  return (
    <form action={action} className="space-y-2">
      <Message state={state} />
      <input type="hidden" name="plan" value={plan} />
      <div className="flex gap-3 text-sm">
        {[["month", "Mensuel"], ["year", "Annuel"]].map(([v, l]) => (
          <label key={v} className="flex items-center gap-1">
            <input type="radio" name="interval" value={v} checked={interval === v} onChange={() => setPeriod(v)} /> {l}
          </label>
        ))}
      </div>
      <Submit className="btn w-full">{trial ? `Essayer ${trial} jours` : "S'abonner"}</Submit>
    </form>
  );
}

export function PortalButton() {
  const [state, action] = useActionState(portalAction, {} as FormState);
  return (
    <form action={action} className="space-y-2">
      <Message state={state} />
      <Submit className="btn-ghost">Gérer l&apos;abonnement</Submit>
    </form>
  );
}

export function MobileMoneyForm({ plans, months }: { plans: { id: string; label: string }[]; months: readonly number[] }) {
  const [state, action] = useActionState(mobileMoneyAction, {} as FormState);
  return (
    <form action={action} className="flex flex-wrap items-end gap-3">
      <div className="w-full"><Message state={state} /></div>
      <div>
        <label htmlFor="mm-plan" className="label">Plan</label>
        <select id="mm-plan" name="plan" className="input">
          {plans.map((p) => <option key={p.id} value={p.id}>{p.label}</option>)}
        </select>
      </div>
      <div>
        <label htmlFor="mm-months" className="label">Durée</label>
        <select id="mm-months" name="months" className="input" defaultValue="1">
          {months.map((m) => <option key={m} value={m}>{m} mois</option>)}
        </select>
      </div>
      <Submit>Payer en Mobile Money</Submit>
    </form>
  );
}

export function CheckPaymentButton({ invoiceId }: { invoiceId: string }) {
  const [state, action] = useActionState(checkMobileMoneyAction.bind(null, invoiceId), {} as FormState);
  return (
    <form action={action} className="inline-flex items-center gap-2">
      <Submit className="text-sm text-accent hover:underline">Vérifier le paiement</Submit>
      {(state.ok || state.error) && <span className={`text-xs ${state.ok ? "text-up" : "text-muted"}`}>{state.ok ?? state.error}</span>}
    </form>
  );
}
