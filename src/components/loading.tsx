export function PageSkeleton() {
  return (
    <div className="animate-pulse space-y-4" aria-busy="true" aria-label="Chargement">
      <div className="h-8 w-48 rounded bg-line" />
      <div className="h-24 rounded-lg bg-line/60" />
      <div className="h-64 rounded-lg bg-line/60" />
    </div>
  );
}
