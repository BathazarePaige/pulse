import { AppError } from "../errors";

// Le client de l'API Tara (https://www.dklo.co/api/tara) : POST, JSON, la clé et le
// businessId dans le corps (et en Bearer, comme le SDK officiel). Un HTTP 200 peut
// porter un échec : on lit toujours status.

const BASE = "https://www.dklo.co/api/tara";

export const taraConfigured = () => !!process.env.TARA_API_KEY && !!process.env.TARA_BUSINESS_ID;

type Fetch = typeof fetch;
let doFetch: Fetch = (...a) => fetch(...a);
/** Pour les tests : un faux Tara. */
export function setTaraFetchForTests(f: Fetch | null) {
  doFetch = f ?? ((...a) => fetch(...a));
}

interface TaraResponse {
  status?: string;
  message?: string;
  [k: string]: unknown;
}

const norm = (s: unknown) => String(s ?? "").toUpperCase();

async function post(path: string, payload: Record<string, unknown>): Promise<TaraResponse> {
  if (!taraConfigured()) throw new AppError("unavailable", "le Mobile Money n'est pas configuré (TARA_API_KEY, TARA_BUSINESS_ID)");
  const apiKey = process.env.TARA_API_KEY!, businessId = process.env.TARA_BUSINESS_ID!;
  let res: Response;
  try {
    res = await doFetch(`${BASE}${path}`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Authorization: `Bearer ${apiKey}` },
      body: JSON.stringify({ apiKey, businessId, ...payload }),
      signal: AbortSignal.timeout(60_000), // pas de nouvel essai automatique chez Tara : on borne
    });
  } catch (err) {
    console.error("[tara]", path, err);
    throw new AppError("unavailable", "le service de paiement Mobile Money ne répond pas, réessayez dans un moment");
  }
  const data = (await res.json().catch(() => ({}))) as TaraResponse;
  if (!res.ok || ["FAILURE", "FAILED"].includes(norm(data.status))) {
    console.error("[tara]", path, res.status, data);
    throw new AppError("unavailable", "le service de paiement Mobile Money a refusé la demande");
  }
  return data;
}

/** Un lien de paiement (Mobile Money, Wave, carte…) pour un montant en FCFA. */
export async function paymentLink(input: {
  productId: string;
  name: string;
  description: string;
  amountXaf: number;
  webhookUrl: string;
  returnUrl: string;
}): Promise<string> {
  if (!Number.isInteger(input.amountXaf) || input.amountXaf <= 0) throw new Error("montant FCFA entier attendu");
  const data = await post("/paymentlinks", {
    productId: input.productId,
    productName: input.name,
    productPrice: input.amountXaf,
    productDescription: input.description,
    webHookUrl: input.webhookUrl,
    returnUrl: input.returnUrl,
  });
  // Trois formes de réponse circulent selon la doc : on prend la première URL présente.
  const url = data.generalLink ?? data.paymentUrl ?? data.paymentLink;
  if (typeof url !== "string" || !url.startsWith("https://")) {
    console.error("[tara] pas de lien dans la réponse", data);
    throw new AppError("unavailable", "le service de paiement n'a pas donné de lien");
  }
  return url;
}

export type TaraStatus = "SUCCESS" | "PENDING" | "FAILURE";

/** Le statut d'un paiement, demandé à Tara : c'est ce qui fait foi, pas le webhook. */
export async function transactionStatus(productId: string): Promise<TaraStatus> {
  const data = await post("/transactions/status", { productId }).catch((err) => {
    if (err instanceof AppError && /refusé/.test(err.message)) return { status: "FAILURE" };
    throw err;
  });
  const s = norm(data.status);
  return s === "SUCCESS" || s === "PAID" ? "SUCCESS" : s === "PENDING" ? "PENDING" : "FAILURE";
}
