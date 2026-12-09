import { withTenant } from "../db";
import { invalid, notFound } from "../errors";
import { isUuid } from "../ids";
import { CHANNELS, TOPICS, topicsFor, type Channel } from "./kinds";
import type { Session } from "../identity/auth";

export interface InboxItem {
  id: string;
  title: string;
  body: string;
  readAt: Date | null;
  createdAt: Date;
}

/** Les 50 derniers messages de la personne, dans son organisation. */
export function listInbox(who: Session): Promise<InboxItem[]> {
  return withTenant(who.organizationId, (tx) => tx<InboxItem[]>`
    SELECT id, title, body, read_at AS "readAt", created_at AS "createdAt"
    FROM inbox WHERE user_id = ${who.userId} ORDER BY id DESC LIMIT 50`);
}

export async function unreadCount(who: Session): Promise<number> {
  const [r] = await withTenant(who.organizationId, (tx) => tx<{ n: number }[]>`
    SELECT count(*)::int AS n FROM inbox WHERE user_id = ${who.userId} AND read_at IS NULL`);
  return r.n;
}

/** Marque un message comme lu, ou tous si id est absent. */
export async function markRead(who: Session, id?: string): Promise<void> {
  if (id !== undefined && !isUuid(id)) throw invalid("id doit être un UUID");
  const rows = await withTenant(who.organizationId, (tx) => tx`
    UPDATE inbox SET read_at = coalesce(read_at, now())
    WHERE user_id = ${who.userId} ${id ? tx`AND id = ${id}` : tx``} RETURNING id`);
  if (id && rows.length === 0) throw notFound("pas de message de ce nom");
}

export interface Preference {
  topic: string;
  label: string;
  channel: Channel;
  enabled: boolean;
  required: boolean;
}

/** Ce que la personne reçoit, sur chaque canal : son choix, ou la valeur par défaut (activé). */
export async function getPreferences(who: Session): Promise<Preference[]> {
  const rows = await withTenant(who.organizationId, (tx) => tx<{ topic: string; channel: string; enabled: boolean }[]>`
    SELECT topic, channel, enabled FROM preferences WHERE user_id = ${who.userId}`);
  const off = new Set(rows.filter((r) => !r.enabled).map((r) => `${r.topic}/${r.channel}`));
  return topicsFor(who.role).flatMap((t) => CHANNELS.map((c) => ({
    topic: t.name, label: t.label, channel: c, required: t.required,
    enabled: t.required || !off.has(`${t.name}/${c}`),
  })));
}

/** Active ou coupe un sujet sur un canal. Un sujet obligatoire ne se coupe pas : vérifié ici, pas dans le client. */
export async function setPreference(who: Session, topic: string, channel: string, enabled: boolean): Promise<void> {
  const t = TOPICS.find((x) => x.name === topic);
  if (!t || !(CHANNELS as readonly string[]).includes(channel)) throw invalid("ce sujet ou ce canal n'existe pas");
  if (t.required && !enabled) throw invalid(`${t.label} ne peut pas être coupé`);
  await withTenant(who.organizationId, (tx) => tx`
    INSERT INTO preferences (tenant_id, user_id, topic, channel, enabled)
    VALUES (${who.organizationId}, ${who.userId}, ${topic}, ${channel}, ${enabled})
    ON CONFLICT (tenant_id, user_id, topic, channel) DO UPDATE SET enabled = excluded.enabled, changed_at = now()`);
}
