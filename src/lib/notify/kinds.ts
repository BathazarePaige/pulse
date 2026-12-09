import type { Role } from "../authz";

// Un sujet est ce qu'une personne peut couper, un canal à la fois. to est qui
// en entend parler par défaut : les rôles concernés, ou tout le monde si vide.
export interface Topic {
  name: string;
  label: string;
  to: Role[];
  required: boolean; // personne ne peut le couper
}

export const MONITORS: Topic = { name: "monitors", label: "Pannes et retours des moniteurs", to: [], required: false };
// Comme en Go : la facturation est obligatoire, pour les owners (qui seuls peuvent payer).
export const BILLING: Topic = { name: "billing", label: "Facturation (paiements, suspension, échéances)", to: ["owner"], required: true };
export const USAGE: Topic = { name: "usage", label: "Quotas et intégrations", to: ["owner", "admin"], required: false };
export const REPORTS: Topic = { name: "reports", label: "Rapport hebdomadaire", to: [], required: false };

/** Les sujets, dans l'ordre où on les montre. */
export const TOPICS: Topic[] = [MONITORS, BILLING, USAGE, REPORTS];

/** Les sujets qui concernent une personne, selon son rôle. */
export const topicsFor = (role: Role) => TOPICS.filter((t) => t.to.length === 0 || t.to.includes(role));

export const CHANNELS = ["email", "inbox"] as const;
export type Channel = (typeof CHANNELS)[number];
export const CHANNEL_LABEL: Record<Channel, string> = { email: "Email", inbox: "Dans Pulse" };

/** Une sorte de message : son modèle, et le sujet dont il fait partie. */
export type KindName =
  | "monitor_down" | "monitor_up"
  | "payment_failed" | "suspended" | "reactivated" | "mobile_money_due"
  | "quota_reached" | "webhook_disabled" | "weekly_report";
export interface Kind {
  name: KindName;
  topic: Topic;
}
const kind = (name: KindName, topic: Topic): Kind => ({ name, topic });
export const MONITOR_DOWN = kind("monitor_down", MONITORS);
export const MONITOR_UP = kind("monitor_up", MONITORS);
export const PAYMENT_FAILED = kind("payment_failed", BILLING);
export const SUSPENDED = kind("suspended", BILLING);
export const REACTIVATED = kind("reactivated", BILLING);
export const MOBILE_MONEY_DUE = kind("mobile_money_due", BILLING);
export const QUOTA_REACHED = kind("quota_reached", USAGE);
export const WEBHOOK_DISABLED = kind("webhook_disabled", USAGE);
export const WEEKLY_REPORT = kind("weekly_report", REPORTS);
export const KINDS: Record<KindName, Kind> = Object.fromEntries(
  [MONITOR_DOWN, MONITOR_UP, PAYMENT_FAILED, SUSPENDED, REACTIVATED, MOBILE_MONEY_DUE, QUOTA_REACHED, WEBHOOK_DISABLED, WEEKLY_REPORT]
    .map((k) => [k.name, k]),
) as Record<KindName, Kind>;

/** Un moniteur tombé ou revenu. Les dates sont en ISO, car elles passent par du JSON. */
export interface Alert {
  monitorId: string;
  name: string;
  error?: string; // pourquoi il est down, dans les mots de la vérification
  since?: string; // la première vérification ratée
  downForMs?: number; // combien de temps il est resté down, une fois revenu
}

export interface Alerts {
  org: string;
  monitors: Alert[];
}

// Ce que les autres messages emportent. org est ajouté par notify().

export interface BillingNotice {
  org: string;
  plan: string; // son nom
  amount?: string; // « 29,00 € »
  attempt?: number;
  until?: string; // ISO : la fin de la période payée
  days?: number; // jours avant l'échéance
}

export interface QuotaNotice {
  org: string;
  level: number; // 80, 100
  checks: number;
  quota: number;
  period: string; // AAAA-MM
}

export interface WebhookNotice {
  org: string;
  url: string;
  failures: number;
}

export interface ReportLine {
  name: string;
  checks: number;
  uptime: number | null; // en %, null sans vérification
  avgMs: number | null;
  incidents: number;
}

export interface WeeklyReport {
  org: string;
  week: string; // « 2026-W50 »
  from: string; // ISO
  to: string;
  monitors: ReportLine[];
}
