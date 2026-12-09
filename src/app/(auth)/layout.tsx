import Link from "next/link";

export default function AuthLayout({ children }: LayoutProps<"/">) {
  return (
    <main className="flex flex-1 items-center justify-center px-4 py-16">
      <div className="w-full max-w-sm">
        <Link href="/" className="mb-8 flex items-center gap-2 text-lg font-semibold">
          <span className="size-2.5 rounded-full bg-accent" aria-hidden /> Pulse
        </Link>
        {children}
      </div>
    </main>
  );
}
