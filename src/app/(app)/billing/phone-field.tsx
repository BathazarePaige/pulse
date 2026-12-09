"use client";

import { useId, useState } from "react";
import { COUNTRIES, countryOf, detectCountry, detectOperator, formatNational, paysInFcfa, type Country } from "@/lib/billing/phones";

// Le champ téléphone du canal « Sur mon téléphone » : multi-pays (auto-détection quand
// on colle un numéro avec son indicatif, ou choix du pays), opérateur reconnu par son
// préfixe et montré en grand, sélecteur de secours quand le préfixe est inconnu.

export function PhoneField({ invalid }: { invalid?: string }) {
  const id = useId();
  const [country, setCountry] = useState<Country>(COUNTRIES[0]);
  const [national, setNational] = useState("");
  const [picked, setPicked] = useState<string | null>(null); // choisi à la main
  const [open, setOpen] = useState(false);

  const digits = national.replace(/\D/g, "");
  const detected = detectOperator(country, digits);
  const wave = country.operators.find((o) => o.wave);
  const operator = country.operators.find((o) => o.id === picked) ?? detected;
  const unknown = digits.length >= 3 && !detected && !country.operators.find((o) => o.id === picked && !o.wave);

  const onInput = (raw: string) => {
    const found = detectCountry(raw);
    if (found) {
      setCountry(found.country);
      setPicked(null);
      setNational(formatNational(found.country, found.national));
      return;
    }
    setNational(formatNational(country, raw));
    if (picked && !country.operators.find((o) => o.id === picked)?.wave) setPicked(null);
  };

  return (
    <div className="space-y-2">
      <label htmlFor={`${id}-phone`} className="label">Numéro Mobile Money</label>
      <input type="hidden" name="country" value={country.code} />
      <input type="hidden" name="operator" value={operator?.id ?? ""} />
      <div className="flex items-stretch gap-2">
        <div className="relative">
          <button type="button" aria-haspopup="listbox" aria-expanded={open} aria-label={`Pays : ${country.name}, +${country.dial}`}
            onClick={() => setOpen(!open)}
            className="flex h-full items-center gap-1.5 rounded-md border border-line bg-surface px-2.5 text-sm hover:bg-background">
            <span aria-hidden className="text-lg">{country.flag}</span>+{country.dial}<span aria-hidden className="text-muted">▾</span>
          </button>
          {open && (
            <ul role="listbox" aria-label="Pays" className="absolute z-10 mt-1 max-h-72 w-64 overflow-auto rounded-md border border-line bg-surface py-1 shadow-lg">
              {COUNTRIES.map((c) => (
                <li key={c.code} role="option" aria-selected={c.code === country.code}>
                  <button type="button" className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-background"
                    onClick={() => { setCountry(c); setNational(formatNational(c, digits)); setPicked(null); setOpen(false); }}>
                    <span aria-hidden className="text-lg">{c.flag}</span>
                    <span className="flex-1">{c.name}</span>
                    <span className="text-muted">+{c.dial}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
        <input id={`${id}-phone`} name="phone" inputMode="tel" autoComplete="tel-national" required
          value={national} onChange={(e) => onInput(e.target.value)} onPaste={(e) => { e.preventDefault(); onInput(e.clipboardData.getData("text")); }}
          placeholder={country.placeholder} maxLength={country.placeholder.length}
          aria-invalid={invalid === "phone" || invalid === "country" || undefined}
          className="input flex-1 font-mono tracking-wide" />
        <OperatorBadge op={operator} />
      </div>

      {!paysInFcfa(country) && (
        <p className="text-xs text-down">
          Le paiement sur le téléphone n&apos;est pas encore ouvert en {country.currency} : choisissez Carte bancaire ou Page web Tara.
        </p>
      )}

      {unknown && !picked && (
        <div role="group" aria-labelledby={`${id}-unk`} className="rounded-md border border-line bg-background p-3">
          <p id={`${id}-unk`} className="text-sm font-medium">Numéro de téléphone non reconnu</p>
          <p className="mb-2 text-xs text-muted">
            Votre préfixe n&apos;a pas été identifié automatiquement. Choisissez votre opérateur pour {country.name} :
          </p>
          <div className="flex flex-wrap gap-2">
            {country.operators.filter((o) => !o.wave).map((o) => (
              <button key={o.id} type="button" onClick={() => setPicked(o.id)}
                className="rounded-md border px-3 py-1.5 text-sm font-medium" style={{ borderColor: o.color, background: `${o.color}22` }}>
                {o.name}
              </button>
            ))}
          </div>
        </div>
      )}

      {wave && (
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={picked === wave.id} onChange={(e) => setPicked(e.target.checked ? wave.id : null)} />
          Payer avec Wave (vous validez sur la page ou l&apos;application Wave)
        </label>
      )}
    </div>
  );
}

/** Le badge opérateur : 64 × 48, teinté à ses couleurs. Vide tant que rien n'est reconnu. */
function OperatorBadge({ op }: { op: { name: string; color: string; ink: string } | null }) {
  return (
    <div aria-live="polite" aria-label={op ? `Opérateur : ${op.name}` : "Opérateur pas encore reconnu"}
      className="flex h-12 w-16 shrink-0 items-center justify-center rounded-md border text-center text-[11px] font-bold leading-tight"
      style={op ? { background: op.color, color: op.ink, borderColor: op.color } : { borderColor: "var(--line)", color: "var(--muted)" }}>
      {op ? op.name.replace(" Money", "").replace(" MoMo", "") : "?"}
    </div>
  );
}

export { countryOf };
