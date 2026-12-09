import Link from "next/link";
import { requireSession } from "@/lib/session";
import { listInbox } from "@/lib/notify/inbox";
import { markReadAction } from "@/app/actions/notify";
import { ago } from "@/components/status";

export default async function InboxPage() {
  const s = await requireSession();
  const items = await listInbox(s);
  const unread = items.some((i) => !i.readAt);
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-semibold">Notifications</h1>
        <div className="flex items-center gap-3 text-sm">
          <Link href="/settings/notifications" className="text-muted hover:underline">Réglages</Link>
          {unread && <form action={markReadAction.bind(null, undefined)}><button className="btn-ghost">Tout marquer comme lu</button></form>}
        </div>
      </div>
      {items.length === 0 ? (
        <div className="card text-center text-muted">Rien pour l&apos;instant. Vous serez prévenu ici quand un moniteur tombe ou revient.</div>
      ) : (
        <ul className="space-y-3">
          {items.map((i) => (
            <li key={i.id} className={`card ${i.readAt ? "opacity-70" : "border-l-4 border-l-accent"}`}>
              <div className="flex items-start justify-between gap-4">
                <div>
                  <p className="font-medium">{i.title}</p>
                  <p className="mt-1 whitespace-pre-line text-sm text-muted">{i.body}</p>
                </div>
                <div className="shrink-0 text-right text-xs text-muted">
                  <p>{ago(i.createdAt)}</p>
                  {!i.readAt && (
                    <form action={markReadAction.bind(null, i.id)} className="mt-2">
                      <button className="hover:underline">Marquer comme lu</button>
                    </form>
                  )}
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
