import type { Alerts, BillingNotice, Kind, QuotaNotice, WebhookNotice, WeeklyReport } from "./kinds";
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

function layout(title: string, color: string, inner: string, path = "/monitors", cta = "Ouvrir Pulse"): string {
  return `<div style="font-family:system-ui,sans-serif;max-width:560px;margin:auto;padding:24px;color:#1c1c1a">
<h2 style="margin:0 0 12px;color:${color}">${esc(title)}</h2>${inner}
<p style="margin-top:24px"><a href="${baseUrl()}${path}" style="color:#1f6f5c">${esc(cta)}</a></p>
<p style="font-size:12px;color:#6b6b66">Vous recevez cet email parce que vous êtes membre de l'organisation. Réglez vos alertes dans Pulse, rubrique Notifications.</p></div>`;
}

const RED = "#c2362b", GREEN = "#1f8a4c", INK = "#1c1c1a", AMBER = "#a86a00";

/** Un message simple : un titre, des paragraphes, un lien. Le texte brut suit le HTML. */
function simple(subject: string, title: string, color: string, paragraphs: string[], path: string, cta: string): Rendered {
  return {
    subject,
    text: `${paragraphs.join("\n\n")}\n\n${cta} : ${baseUrl()}${path}`,
    html: layout(title, color, paragraphs.map((p) => `<p>${esc(p)}</p>`).join(""), path, cta),
  };
}

const day = (iso: string) => new Intl.DateTimeFormat("fr-FR", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(iso));
const nf = new Intl.NumberFormat("fr-FR");

export function render(kind: Kind, data: unknown): Rendered {
  switch (kind.name) {
    case "monitor_down":
    case "monitor_up":
      return monitors(kind, data as Alerts);
    case "payment_failed": {
      const b = data as BillingNotice;
      return simple(`${b.org} : le paiement de votre abonnement a échoué`, "Le paiement a échoué", RED, [
        `Stripe n'a pas pu prélever ${b.amount ?? "votre abonnement"} pour le plan ${b.plan}${b.attempt && b.attempt > 1 ? ` (tentative ${b.attempt})` : ""}.`,
        "Stripe réessaie dans les prochains jours. Pour éviter la suspension des vérifications, mettez à jour votre moyen de paiement depuis la page Facturation.",
      ], "/billing", "Mettre à jour le paiement");
    }
    case "suspended": {
      const b = data as BillingNotice;
      return simple(`${b.org} : organisation suspendue pour impayé`, "Organisation suspendue", RED, [
        `Après plusieurs tentatives, le paiement du plan ${b.plan} n'a pas abouti. Les vérifications de vos moniteurs sont arrêtées.`,
        "Rien n'est effacé : tout repart dès que le paiement passe.",
      ], "/billing", "Régler le paiement");
    }
    case "reactivated": {
      const b = data as BillingNotice;
      return simple(`${b.org} : c'est reparti`, "Organisation rétablie", GREEN, [
        `Le paiement est passé : le plan ${b.plan} est de nouveau actif et les vérifications ont repris.`,
      ], "/monitors", "Ouvrir Pulse");
    }
    case "mobile_money_due": {
      const b = data as BillingNotice;
      const when = b.days === 1 ? "demain" : `dans ${b.days} jours`;
      return simple(`${b.org} : votre plan ${b.plan} se termine ${when}`, `Votre plan se termine ${when}`, AMBER, [
        `Le plan ${b.plan}, payé en Mobile Money, court jusqu'au ${day(b.until!)}. Ensuite, et après 3 jours de grâce, l'organisation repasse au plan gratuit.`,
        "Pour continuer, payez un ou plusieurs mois d'avance depuis la page Facturation.",
      ], "/billing", "Prolonger mon plan");
    }
    case "quota_reached": {
      const q = data as QuotaNotice;
      const full = q.level >= 100;
      return simple(
        `${q.org} : ${q.level} % du quota de vérifications du mois`,
        full ? "Quota de vérifications atteint" : `${q.level} % du quota de vérifications`,
        full ? RED : AMBER,
        [
          `Ce mois-ci, ${nf.format(q.checks)} vérifications sur les ${nf.format(q.quota)} de votre plan ont été faites.`,
          full
            ? "Au-delà de 10 % de marge, les vérifications sont sautées jusqu'au début du mois prochain. Un plan au-dessus les fait reprendre tout de suite."
            : "Rien ne change pour l'instant. À 110 %, les vérifications seraient sautées jusqu'au mois prochain.",
        ], "/billing", "Voir l'usage");
    }
    case "webhook_disabled": {
      const w = data as WebhookNotice;
      return simple(`${w.org} : un webhook a été désactivé`, "Webhook désactivé", RED, [
        `L'URL ${w.url} n'a accepté aucun des ${w.failures} derniers événements, malgré les reprises. Nous avons arrêté de lui en envoyer.`,
        "Corrigez le point d'arrivée, puis réactivez-le : les événements en échec peuvent être renvoyés.",
      ], "/settings/webhooks", "Voir les webhooks");
    }
    case "weekly_report":
      return weekly(data as WeeklyReport);
  }
}

function weekly(r: WeeklyReport): Rendered {
  const pct = (u: number | null) => (u === null ? "—" : `${u.toFixed(u === 100 ? 0 : 2).replace(".", ",")} %`);
  const ms = (m: number | null) => (m === null ? "—" : `${nf.format(Math.round(m))} ms`);
  const sorted = [...r.monitors].sort((a, b) => (a.uptime ?? 101) - (b.uptime ?? 101));
  const incidents = r.monitors.reduce((n, m) => n + m.incidents, 0);
  const span = `du ${day(r.from)} au ${day(r.to)}`;
  const intro = incidents === 0
    ? `Aucune panne cette semaine (${span}).`
    : `${incidents} panne${incidents > 1 ? "s" : ""} cette semaine (${span}).`;
  const text = [intro, "", ...sorted.map((m) => `- ${m.name} : ${pct(m.uptime)} de disponibilité, ${ms(m.avgMs)} en moyenne, ${m.incidents} panne(s)`)].join("\n");
  const cell = "padding:6px 8px;border-bottom:1px solid #e6e4dc;text-align:right";
  const rows = sorted.map((m) => `<tr><td style="${cell};text-align:left">${esc(m.name)}</td><td style="${cell};color:${
    m.uptime !== null && m.uptime < 99 ? RED : INK}">${pct(m.uptime)}</td><td style="${cell}">${ms(m.avgMs)}</td><td style="${cell}">${m.incidents}</td></tr>`).join("");
  const table = `<table style="border-collapse:collapse;width:100%;font-size:14px"><thead><tr>
<th style="${cell};text-align:left">Moniteur</th><th style="${cell}">Disponibilité</th><th style="${cell}">Réponse</th><th style="${cell}">Pannes</th></tr></thead><tbody>${rows}</tbody></table>`;
  return {
    subject: `${r.org} : votre semaine (${r.week})`,
    text: `${text}\n\nOuvrir Pulse : ${baseUrl()}/monitors`,
    html: layout(`Votre semaine, ${span}`, INK, `<p>${esc(intro)}</p>${table}`),
  };
}

function monitors(kind: Kind, data: Alerts): Rendered {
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
    const html = layout(title, RED, one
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
  const html = layout(title, GREEN, one
    ? `<p>Il répond de nouveau, après ${esc(took(one.downForMs ?? 0))} de panne.</p>`
    : `<ul>${shown.map((a) => `<li><b>${esc(a.name)}</b>, après ${esc(took(a.downForMs ?? 0))} de panne</li>`).join("")}${more ? `<li>et ${more} autres</li>` : ""}</ul>`);
  return { subject, text, html };
}
