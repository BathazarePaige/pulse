import type { Alerts, Kind } from "./kinds";
import { baseUrl } from "../identity/mail";

// Les messages, en français. Un seul moniteur a son propre message ; plusieurs
// tombés ensemble n'en font qu'un, qui en nomme dix au plus.

const SHOWN = 10;

export interface Rendered {
  subject: string;
  text: string;
  html: string;
}

const esc = (s: string) =>
  s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

/** « mer. 9 déc. à 14:03:05 UTC » */
export function when(iso: string): string {
  const d = new Date(iso);
  const day = new Intl.DateTimeFormat("fr-FR", { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }).format(d);
  const time = new Intl.DateTimeFormat("fr-FR", { hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "UTC" }).format(d);
  return `${day} à ${time} UTC`;
}

const plural = (n: number, unit: string) => `${n} ${unit}${n > 1 ? "s" : ""}`;

/** « 3 minutes », « 1 heure 5 minutes » */
export function took(ms: number): string {
  const s = Math.round(ms / 1000);
  if (s < 60) return plural(s, "seconde");
  const m = Math.round(s / 60);
  if (m < 60) return plural(m, "minute");
  const h = Math.floor(m / 60);
  return m % 60 ? `${plural(h, "heure")} ${plural(m % 60, "minute")}` : plural(h, "heure");
}

function layout(title: string, color: string, inner: string): string {
  return `<div style="font-family:system-ui,sans-serif;max-width:560px;margin:auto;padding:24px;color:#1c1c1a">
<h2 style="margin:0 0 12px;color:${color}">${esc(title)}</h2>${inner}
<p style="margin-top:24px"><a href="${baseUrl()}/monitors" style="color:#1f6f5c">Ouvrir Pulse</a></p>
<p style="font-size:12px;color:#6b6b66">Vous recevez cet email parce que vous êtes membre de l'organisation. Réglez vos alertes dans Pulse, rubrique Notifications.</p></div>`;
}

export function render(kind: Kind, data: Alerts): Rendered {
  const one = data.monitors.length === 1 ? data.monitors[0] : null;
  const shown = data.monitors.slice(0, SHOWN);
  const more = Math.max(data.monitors.length - SHOWN, 0);
  const n = data.monitors.length;

  if (kind.name === "monitor_down") {
    const subject = one ? `${data.org} : ${one.name} est down` : `${data.org} : ${n} moniteurs sont down`;
    const title = one ? `${one.name} est down` : `${n} moniteurs sont down`;
    const lines = shown.map((a) => `- ${a.name}, depuis ${when(a.since!)} : ${a.error}`);
    if (more) lines.push(`- et ${more} autres`);
    const text = one
      ? `${one.name} est down. Toutes les vérifications depuis ${when(one.since!)} ont échoué.\nLa dernière a dit : ${one.error}.`
      : `${n} moniteurs sont tombés ensemble. Quand autant tombent d'un coup, c'est souvent une seule cause.\n${lines.join("\n")}`;
    const outro = "Nous continuons de vérifier, et nous vous écrirons dès que ça revient.";
    const html = layout(title, "#c2362b", one
      ? `<p>Toutes les vérifications depuis ${esc(when(one.since!))} ont échoué. La dernière a dit : ${esc(one.error ?? "")}.</p><p>${outro}</p>`
      : `<p>Ils sont tombés ensemble. Quand autant tombent d'un coup, c'est souvent une seule cause.</p><ul>${shown
          .map((a) => `<li><b>${esc(a.name)}</b>, depuis ${esc(when(a.since!))} : ${esc(a.error ?? "")}</li>`)
          .join("")}${more ? `<li>et ${more} autres</li>` : ""}</ul><p>${outro}</p>`);
    return { subject, text: `${text}\n\n${outro}`, html };
  }

  const subject = one ? `${data.org} : ${one.name} est revenu` : `${data.org} : ${n} moniteurs sont revenus`;
  const title = one ? `${one.name} est revenu` : `${n} moniteurs sont revenus`;
  const lines = shown.map((a) => `- ${a.name}, après ${took(a.downForMs ?? 0)} de panne`);
  if (more) lines.push(`- et ${more} autres`);
  const text = one ? `${one.name} répond de nouveau, après ${took(one.downForMs ?? 0)} de panne.` : `${n} moniteurs répondent de nouveau.\n${lines.join("\n")}`;
  const html = layout(title, "#1f8a4c", one
    ? `<p>Il répond de nouveau, après ${esc(took(one.downForMs ?? 0))} de panne.</p>`
    : `<ul>${shown.map((a) => `<li><b>${esc(a.name)}</b>, après ${esc(took(a.downForMs ?? 0))} de panne</li>`).join("")}${more ? `<li>et ${more} autres</li>` : ""}</ul>`);
  return { subject, text, html };
}
