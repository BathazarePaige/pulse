import { sql } from "@/lib/db";

// Pour la sonde de l'hébergeur : 200 si la base répond, 503 sinon.
export async function GET() {
  const started = Date.now();
  try {
    await sql`SELECT 1`;
    return Response.json({ status: "ok", db_ms: Date.now() - started }, { headers: { "Cache-Control": "no-store" } });
  } catch {
    return Response.json({ status: "unavailable" }, { status: 503, headers: { "Cache-Control": "no-store" } });
  }
}
