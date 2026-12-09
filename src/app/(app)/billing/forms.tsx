"use client";

import { useActionState, useState } from "react";
import { subscribeAction, portalAction, mobileMoneyAction, checkMobileMoneyAction } from "@/app/actions/billing";
import { Message, Submit } from "@/components/form";
import { PhoneField } from "./phone-field";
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

const CHANNEL_LABELS = [
  { id: "push", title: "Sur mon téléphone", hint: "MTN, Orange, Moov, Airtel, Wave…" },
  { id: "card", title: "Carte bancaire", hint: "page carte sécurisée Tara" },
  { id: "web", title: "Page web Tara", hint: "PayPal, carte, portefeuilles" },
] as const;

export function MobileMoneyForm({ plans, months }: { plans: { id: string; label: string }[]; months: readonly number[] }) {
  const [state, action] = useActionState(mobileMoneyAction, {} as FormState);
  const [channel, setChannel] = useState<string>("push");
  const waiting = state.data?.waiting as string | undefined;
  return (
    <form action={action} className="space-y-4">
      <Message state={state} />
      {waiting && <CheckPaymentButton invoiceId={waiting} />}
      <div className="flex flex-wrap gap-3">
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
      </div>
      <fieldset>
        <legend className="label">Comment payer</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {CHANNEL_LABELS.map((c) => (
            <label key={c.id} className={`cursor-pointer rounded-md border p-3 text-sm ${channel === c.id ? "border-accent bg-accent/5" : "border-line"}`}>
              <input type="radio" name="channel" value={c.id} checked={channel === c.id} onChange={() => setChannel(c.id)} className="sr-only" />
              <span className="block font-medium">{c.title}</span>
              <span className="text-xs text-muted">{c.hint}</span>
            </label>
          ))}
        </div>
      </fieldset>
      {channel === "push" && <PhoneField invalid={state.field} />}
      <Submit>{channel === "push" ? "Envoyer la demande de paiement" : "Continuer vers le paiement"}</Submit>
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
