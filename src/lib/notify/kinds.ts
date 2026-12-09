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

/** Les sujets, dans l'ordre où on les montre. Les autres (facturation, usage…) viendront avec leurs services. */
export const TOPICS: Topic[] = [MONITORS];

export const CHANNELS = ["email", "inbox"] as const;
export type Channel = (typeof CHANNELS)[number];
export const CHANNEL_LABEL: Record<Channel, string> = { email: "Email", inbox: "Dans Pulse" };

/** Une sorte de message : son modèle, et le sujet dont il fait partie. */
export interface Kind {
  name: "monitor_down" | "monitor_up";
  topic: Topic;
}
export const MONITOR_DOWN: Kind = { name: "monitor_down", topic: MONITORS };
export const MONITOR_UP: Kind = { name: "monitor_up", topic: MONITORS };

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
