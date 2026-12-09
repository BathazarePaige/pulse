import { after, type NextRequest } from "next/server";
import { invoiceOfWebhook, confirmPayment } from "@/lib/billing/mobile-money";

// Les notifications de Tara. Elles ne sont pas signées de façon documentée : on ne les
// croit pas. L'adresse porte la facture et un jeton à elle, et le paiement est
// redemandé à Tara avant de compter. On répond tout de suite, on vérifie après.
export async function POST(req: NextRequest) {
  const q = req.nextUrl.searchParams;
  const invoiceId = q.get("invoice") ?? "";
  const found = await invoiceOfWebhook(invoiceId, q.get("token") ?? "");
  if (!found) return new Response("inconnu", { status: 404 });
  const body = (await req.json().catch(() => ({}))) as { paymentId?: unknown; status?: unknown };
  const paymentId = typeof body.paymentId === "string" ? body.paymentId : undefined;
  after(async () => {
    try {
      await confirmPayment(found.tenantId, invoiceId, paymentId);
    } catch (err) {
      console.error("[tara] confirmation en échec", invoiceId, err);
    }
  });
  return Response.json({ received: true });
}
