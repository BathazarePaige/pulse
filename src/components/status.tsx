export function StatusBadge({ status, paused }: { status: string; paused?: boolean }) {
  const [label, cls] = paused
    ? ["En pause", "bg-muted/15 text-muted"]
    : status === "up"
      ? ["Up", "bg-up/15 text-up"]
      : status === "down"
        ? ["Down", "bg-down/15 text-down"]
        : ["Inconnu", "bg-muted/15 text-muted"];
  return (
    <span className={`inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium ${cls}`}>
      <span className="size-1.5 rounded-full bg-current" aria-hidden />
      {label}
    </span>
  );
}

const rtf = new Intl.RelativeTimeFormat("fr", { numeric: "auto" });

/** « il y a 3 minutes » */
export function ago(d: Date | null): string {
  if (!d) return "jamais";
  const s = Math.round((d.getTime() - Date.now()) / 1000);
  const abs = Math.abs(s);
  if (abs < 60) return rtf.format(s, "second");
  if (abs < 3600) return rtf.format(Math.round(s / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(s / 3600), "hour");
  return rtf.format(Math.round(s / 86400), "day");
}

export const ms = (n: number) => (n < 1 ? "<1 ms" : `${Math.round(n)} ms`);
