"use client";

import { useEffect, useState } from "react";
import Link from "next/link";

export function InboxBadge({ initial }: { initial: number }) {
  const [unread, setUnread] = useState(initial);
  useEffect(() => {
    let alive = true;
    const tick = async () => {
      if (document.hidden) return;
      try {
        const r = await fetch("/api/inbox", { cache: "no-store" });
        if (r.ok && alive) setUnread((await r.json()).unread);
      } catch {}
    };
    const t = setInterval(tick, 15_000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      alive = false;
      clearInterval(t);
      document.removeEventListener("visibilitychange", tick);
    };
  }, []);
  return (
    <Link href="/inbox" className="relative text-muted hover:text-foreground" aria-label={`Notifications, ${unread} non lues`}>
      Notifications
      {unread > 0 && (
        <span className="ml-1 rounded-full bg-down px-1.5 py-0.5 text-xs font-semibold text-white tabular-nums">{unread}</span>
      )}
    </Link>
  );
}
