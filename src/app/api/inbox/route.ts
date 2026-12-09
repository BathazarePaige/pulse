import { getSession } from "@/lib/session";
import { unreadCount } from "@/lib/notify/inbox";

// Le nombre de messages non lus, pour le badge de l'en-tête. Il le redemande
// régulièrement : c'est notre boîte de réception « en direct ».
export async function GET() {
  const s = await getSession();
  if (!s) return Response.json({ unread: 0 }, { status: 401 });
  return Response.json({ unread: await unreadCount(s) }, { headers: { "Cache-Control": "no-store" } });
}
