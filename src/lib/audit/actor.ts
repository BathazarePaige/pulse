// Qui fait une action, pour le journal d'audit. Port des acteurs de internal/platform/audit.

export interface Actor {
  kind: "person" | "key" | "pulse";
  id: string; // l'id d'une personne, le préfixe d'une clé, ou ce que fait Pulse
  name: string; // un email, le nom d'une clé, « Pulse »
  address?: string; // d'où, quand on le sait
  client?: string; // le User-Agent
}

export interface Origin { address?: string; client?: string }

export const person = (userId: string, email: string, origin: Origin = {}): Actor =>
  ({ kind: "person", id: userId, name: email, ...origin });

export const pulse = (what: string): Actor => ({ kind: "pulse", id: what, name: "Pulse" });

/** L'acteur d'une session : la personne, depuis là où elle est. */
export const ofSession = (s: { userId: string; email: string; origin?: Origin }): Actor =>
  person(s.userId, s.email, s.origin);
