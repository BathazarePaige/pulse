"use client";

import { useActionState, useState, useTransition } from "react";
import { enrollAction, confirmAction, regenerateAction, disableAction } from "@/app/actions/security";
import { Field, Message, Submit } from "@/components/form";
import type { FormState } from "@/app/actions/state";

function Codes({ codes }: { codes: string[] }) {
  return (
    <div className="space-y-2">
      <p className="text-sm">
        Gardez ces codes de secours en lieu sûr. Chacun ouvre une session une seule fois si vous n&apos;avez
        plus votre téléphone. Ils ne seront plus affichés.
      </p>
      <ul className="grid grid-cols-2 gap-2 rounded-md bg-background p-3 font-mono text-sm" aria-label="Codes de secours">
        {codes.map((c) => <li key={c}>{c}</li>)}
      </ul>
    </div>
  );
}

function Badge({ on }: { on: boolean }) {
  return (
    <span className={`rounded-full px-2 py-0.5 text-xs ${on ? "bg-up/10 text-up" : "bg-background text-muted"}`}>
      {on ? "Activée" : "Désactivée"}
    </span>
  );
}

export function TwoFactor({ enabled, left }: { enabled: boolean; left: number }) {
  // Les codes de secours s'affichent une fois : on garde la carte d'inscription
  // à l'écran après la confirmation, et le badge change ici, sans recharger la page.
  const [justEnabled, setJustEnabled] = useState(false);
  const on = enabled || justEnabled;
  return (
    <section className="card space-y-4">
      <div className="flex items-center justify-between">
        <h2 className="text-lg font-semibold">Double authentification</h2>
        <Badge on={on} />
      </div>
      {enabled ? <Manage left={left} /> : <Enroll onEnabled={() => setJustEnabled(true)} />}
    </section>
  );
}

function Enroll({ onEnabled }: { onEnabled: () => void }) {
  const [started, setStarted] = useState<FormState>({});
  const [busy, start] = useTransition();
  const [state, confirm] = useActionState(async (prev: FormState, f: FormData) => {
    const next = await confirmAction(prev, f);
    if (next.data?.codes) onEnabled();
    return next;
  }, {} as FormState);
  const codes = state.data?.codes as string[] | undefined;
  const setup = started.data as { secret: string; qr: string } | undefined;

  if (codes) return <div className="space-y-4"><Message state={state} /><Codes codes={codes} /></div>;

  if (!setup) {
    return (
      <div className="space-y-3">
        <p className="text-sm text-muted">
          En plus du mot de passe, la connexion demandera un code à six chiffres donné par une application
          (Google Authenticator, 1Password, Authy, Bitwarden…).
        </p>
        <Message state={started} />
        <button className="btn" disabled={busy} onClick={() => start(async () => setStarted(await enrollAction()))}>
          {busy ? "…" : "Activer"}
        </button>
      </div>
    );
  }

  return (
    <form action={confirm} className="space-y-4">
      <p className="text-sm">1. Scannez ce QR code avec votre application.</p>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img src={setup.qr} alt="QR code à scanner" width={220} height={220} className="rounded-md bg-white p-2" />
      <p className="text-xs text-muted">
        Ou entrez cette clé à la main : <code className="break-all font-mono">{setup.secret}</code>
      </p>
      <p className="text-sm">2. Entrez le code qu&apos;elle affiche.</p>
      <Message state={state} />
      <Field label="Code" name="code" inputMode="numeric" autoComplete="one-time-code" required state={state} />
      <Submit>Confirmer</Submit>
    </form>
  );
}

function Manage({ left }: { left: number }) {
  const [regen, regenerate] = useActionState(regenerateAction, {} as FormState);
  const [off, disable] = useActionState(disableAction, {} as FormState);
  const codes = regen.data?.codes as string[] | undefined;
  return (
    <div className="space-y-6">
      <p className="text-sm text-muted">
        Il vous reste {left} code{left > 1 ? "s" : ""} de secours.
        {left <= 3 && " Pensez à en générer de nouveaux."}
      </p>
      <form action={regenerate} className="space-y-3">
        <h3 className="font-medium">Nouveaux codes de secours</h3>
        <Message state={regen} />
        {codes && <Codes codes={codes} />}
        <Field label="Code actuel de l'application" name="code" autoComplete="one-time-code" required state={regen} />
        <Submit className="btn-ghost">Générer de nouveaux codes</Submit>
      </form>
      <form action={disable} className="space-y-3 border-t border-line pt-4">
        <h3 className="font-medium">Désactiver</h3>
        <Message state={off} />
        <Field label="Code de l'application ou de secours" name="code" id="disable-code" required state={off} />
        <Submit className="btn-danger">Désactiver la double authentification</Submit>
      </form>
    </div>
  );
}
