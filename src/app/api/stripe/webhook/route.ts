import { verifyWebhook, handleEvent } from "@/lib/billing/stripe";

// Les webhooks de Stripe. La signature est vérifiée sur le corps brut, avant tout.
export async function POST(req: Request) {
  const payload = await req.text();
  let event;
  try {
    event = verifyWebhook(payload, req.headers.get("stripe-signature") ?? "");
  } catch (err) {
    console.warn("[stripe] webhook refusé :", (err as Error).message);
    return new Response("signature invalide", { status: 400 });
  }
  try {
    const fresh = await handleEvent(event);
    return Response.json({ received: true, duplicate: !fresh });
  } catch (err) {
    // 500 : Stripe réessaiera plus tard.
    console.error("[stripe] événement non traité", event.id, event.type, err);
    return new Response("erreur", { status: 500 });
  }
}
