// Les numéros Mobile Money des pays Tara : indicatif, longueur, opérateurs et leurs
// préfixes. Partagé par le formulaire (détection en direct) et le serveur (validation).
// Les plans de numérotation bougent : un préfixe inconnu n'est jamais bloquant, la
// personne choisit son opérateur (sélecteur de secours).

export interface Operator {
  id: string;
  name: string;
  color: string; // teinte du badge
  ink: string; // couleur du texte sur cette teinte
  prefix?: RegExp; // sur les chiffres nationaux ; absent : jamais détecté (Wave)
  wave?: boolean; // paiement par redirection (REDIRECT_AUTH), network "wave"
}

export interface Country {
  code: string;
  name: string;
  flag: string;
  dial: string; // sans +
  length: number; // chiffres nationaux
  placeholder: string;
  currency: "XAF" | "XOF" | "CDF" | "GNF";
  operators: Operator[];
}

const MTN = (prefix: RegExp): Operator => ({ id: "mtn", name: "MTN MoMo", color: "#ffcb05", ink: "#1a1a1a", prefix });
const ORANGE = (prefix: RegExp): Operator => ({ id: "orange", name: "Orange Money", color: "#ff7900", ink: "#1a1a1a", prefix });
const MOOV = (prefix?: RegExp): Operator => ({ id: "moov", name: "Moov Money", color: "#0055a5", ink: "#ffffff", prefix });
const AIRTEL = (prefix?: RegExp): Operator => ({ id: "airtel", name: "Airtel Money", color: "#e40000", ink: "#ffffff", prefix });
const WAVE: Operator = { id: "wave", name: "Wave", color: "#1dc8f2", ink: "#0b2545", wave: true };

export const COUNTRIES: Country[] = [
  { code: "CM", name: "Cameroun", flag: "🇨🇲", dial: "237", length: 9, placeholder: "6XX XX XX XX", currency: "XAF",
    operators: [MTN(/^6(?:5[0-4]|7\d|8[0-3])/), ORANGE(/^6(?:4[0-2]|5[5-9]|8[6-9]|9\d)/)] },
  { code: "CI", name: "Côte d'Ivoire", flag: "🇨🇮", dial: "225", length: 10, placeholder: "07 XX XX XX XX", currency: "XOF",
    operators: [ORANGE(/^07/), MTN(/^05/), MOOV(/^01/), WAVE] },
  { code: "SN", name: "Sénégal", flag: "🇸🇳", dial: "221", length: 9, placeholder: "77 XXX XX XX", currency: "XOF",
    operators: [ORANGE(/^7[78]/), { id: "free", name: "Free Money", color: "#cd0a1e", ink: "#ffffff", prefix: /^76/ }, WAVE] },
  { code: "GA", name: "Gabon", flag: "🇬🇦", dial: "241", length: 8, placeholder: "74 XX XX XX", currency: "XAF",
    operators: [AIRTEL(/^(?:0?7[47])/), MOOV(/^(?:0?6[26])/)] },
  { code: "CG", name: "Congo-Brazzaville", flag: "🇨🇬", dial: "242", length: 9, placeholder: "06 XXX XX XX", currency: "XAF",
    operators: [MTN(/^(?:0?6)/), AIRTEL(/^(?:0?[45])/)] },
  { code: "CD", name: "RD Congo", flag: "🇨🇩", dial: "243", length: 9, placeholder: "81 XXX XX XX", currency: "CDF",
    operators: [{ id: "vodacom", name: "M-Pesa", color: "#e60000", ink: "#ffffff", prefix: /^8[123]/ }, AIRTEL(/^9[789]/), ORANGE(/^8[459]/)] },
  { code: "BJ", name: "Bénin", flag: "🇧🇯", dial: "229", length: 8, placeholder: "97 XX XX XX", currency: "XOF",
    operators: [MTN(/^(?:5[12]|6[12679]|9[67])/), MOOV(/^(?:55|6[3458]|9[45])/)] },
  { code: "BF", name: "Burkina Faso", flag: "🇧🇫", dial: "226", length: 8, placeholder: "70 XX XX XX", currency: "XOF",
    operators: [ORANGE(/^(?:5[4-7]|6[4-7]|7[4-7])/), MOOV(/^(?:5[0-3]|6[0-3]|7[0-3])/), WAVE] },
  { code: "GN", name: "Guinée", flag: "🇬🇳", dial: "224", length: 9, placeholder: "62X XX XX XX", currency: "GNF",
    operators: [ORANGE(/^6[12]/), MTN(/^6[56]/)] },
];

export const countryOf = (code: string) => COUNTRIES.find((c) => c.code === code);

/**
 * Le pays d'un numéro tapé ou collé avec son indicatif (« +225 07… », « 00221… »), et
 * les chiffres nationaux qui restent. null si rien ne correspond.
 */
export function detectCountry(raw: string): { country: Country; national: string } | null {
  const t = raw.trim();
  if (!t.startsWith("+") && !t.startsWith("00")) return null;
  const digits = t.replace(/^00/, "").replace(/\D/g, "");
  const c = COUNTRIES.find((x) => digits.startsWith(x.dial));
  return c ? { country: c, national: digits.slice(c.dial.length) } : null;
}

/** L'opérateur que trahit le préfixe, ou null (le sélecteur de secours prend le relais). */
export function detectOperator(country: Country, national: string): Operator | null {
  const n = national.replace(/\D/g, "");
  return country.operators.find((o) => o.prefix?.test(n)) ?? null;
}

/** Les chiffres nationaux, groupés comme le gabarit du pays (« 677 12 34 56 »). */
export function formatNational(country: Country, national: string): string {
  const d = national.replace(/\D/g, "").slice(0, country.length);
  let out = "", i = 0;
  for (const ch of country.placeholder) {
    if (i >= d.length) break;
    if (ch === " ") out += " ";
    else out += d[i++];
  }
  return out;
}

/**
 * Le pays en FCFA (XAF ou XOF, à parité fixe) : le montant d'une facture s'y paie tel
 * quel. Ailleurs (CDF, GNF), Tara attend la devise locale : pas de paiement sur le
 * téléphone tant que le taux n'est pas fixé, la carte et la page web restent possibles.
 */
export const paysInFcfa = (c: Country) => c.currency === "XAF" || c.currency === "XOF";

export interface PhoneInput { country: string; national: string; operator: string }
export interface ValidPhone { country: Country; operator: Operator; e164: string } // e164 sans +

/** Vérifie ce que le formulaire envoie. Le message dit quoi corriger. */
export function validPhone(p: PhoneInput): ValidPhone | { error: string; field: string } {
  const country = countryOf(p.country);
  if (!country) return { error: "pays non pris en charge", field: "country" };
  let national = p.national.replace(/\D/g, "");
  // Le 0 de tête que certains tapent par habitude (Gabon, Congo) n'est pas compté deux fois.
  if (national.length === country.length + 1 && national.startsWith("0") && country.length < 10) national = national.slice(1);
  if (national.length !== country.length) {
    return { error: `un numéro ${country.name === "Cameroun" ? "camerounais" : `de ${country.name}`} a ${country.length} chiffres`, field: "phone" };
  }
  const operator = country.operators.find((o) => o.id === p.operator) ?? detectOperator(country, national);
  if (!operator) return { error: "choisissez votre opérateur", field: "operator" };
  return { country, operator, e164: country.dial + national };
}
