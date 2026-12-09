"use client";

import { useActionState } from "react";
import { Field, Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";

type Values = { name: string; url: string; intervalSeconds: number; timeoutSeconds: number; expectedStatus: number; confirmAfter: number };

export function MonitorForm({
  action, values, submit, minInterval = 30,
}: { action: (s: FormState, f: FormData) => Promise<FormState>; values?: Values; submit: string; minInterval?: number }) {
  const [state, formAction] = useActionState(action, {});
  return (
    <form action={formAction} className="space-y-4">
      <Message state={state} />
      <Field label="Nom" name="name" required maxLength={100} defaultValue={values?.name} state={state} />
      <Field label="Adresse" name="url" type="url" required placeholder="https://example.com/health"
        defaultValue={values?.url} state={state} />
      <div className="grid gap-4 sm:grid-cols-4">
        <Field label="Intervalle (s)" name="interval_seconds" type="number" min={minInterval} max={86400}
          defaultValue={values?.intervalSeconds ?? Math.max(60, minInterval)} state={state} />
        <Field label="Délai max (s)" name="timeout_seconds" type="number" min={1} max={20}
          defaultValue={values?.timeoutSeconds ?? 10} state={state} />
        <Field label="Code attendu" name="expected_status" type="number" min={0} max={599}
          defaultValue={values?.expectedStatus ?? 0} hint="0 = n'importe quel 2xx" state={state} />
        <Field label="Down après" name="confirm_after" type="number" min={1} max={5}
          defaultValue={values?.confirmAfter ?? 2} hint="échecs de suite" state={state} />
      </div>
      <Submit>{submit}</Submit>
    </form>
  );
}
