"use client";

import { useFormStatus } from "react-dom";
import type { FormState } from "@/app/actions/state";

export function Submit({ children, className = "btn" }: { children: React.ReactNode; className?: string }) {
  const { pending } = useFormStatus();
  return (
    <button type="submit" className={className} disabled={pending}>
      {pending ? "…" : children}
    </button>
  );
}

export function Message({ state }: { state: FormState }) {
  if (state.error) {
    return <p role="alert" className="rounded-md bg-down/10 px-3 py-2 text-sm text-down">{state.error}</p>;
  }
  if (state.ok) return <p role="status" className="rounded-md bg-up/10 px-3 py-2 text-sm text-up">{state.ok}</p>;
  return null;
}

export function Field({
  label, name, hint, state, ...input
}: { label: string; name: string; hint?: string; state?: FormState } & React.InputHTMLAttributes<HTMLInputElement>) {
  const bad = state?.field === name;
  return (
    <div>
      <label htmlFor={name} className="label">{label}</label>
      <input id={name} name={name} className="input" aria-invalid={bad || undefined} {...input} />
      {hint && <p className="mt-1 text-xs text-muted">{hint}</p>}
    </div>
  );
}
