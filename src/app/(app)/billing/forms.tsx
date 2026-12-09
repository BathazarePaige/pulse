"use client";

import { useActionState, useState } from "react";
import { subscribeAction, portalAction } from "@/app/actions/billing";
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
