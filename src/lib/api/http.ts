import { AppError, STATUS } from "../errors";
import { connection } from "next/server";
import { person } from "../audit/actor";
import { authenticateKey, type KeyCaller } from "../identity/api-keys";
import { lookupSession } from "../identity/auth";
import { COOKIE } from "../session";
import { admit } from "./ratelimit";

// Les morceaux communs de l'API publique /v1 : authentification par clé API (ou
// cookie de session), erreurs en problem+json (RFC 9457), et réponses JSON.

const PROBLEM_BASE = "https://pulse.test/problems/";

const TITLES: Record<number, [string, string]> = {
  400: ["invalid-request", "Bad Request"],
  401: ["unauthenticated", "Unauthorized"],
  402: ["plan-limit", "Payment Required"],
  403: ["forbidden", "Forbidden"],
  404: ["not-found", "Not Found"],
  409: ["conflict", "Conflict"],
  415: ["unsupported-media-type", "Unsupported Media Type"],
  422: ["idempotency-key-reused", "Unprocessable Content"],
  429: ["too-many-requests", "Too Many Requests"],
  500: ["internal", "Internal Server Error"],
  503: ["unavailable", "Service Unavailable"],
};

export function problem(
  status: number, detail?: string, extra: Record<string, unknown> = {}, headers: HeadersInit = {},
): Response {
  const [slug, title] = TITLES[status] ?? TITLES[500];
  return new Response(JSON.stringify({ type: PROBLEM_BASE + slug, title, status, detail, ...extra }), {
    status,
    headers: { "Content-Type": "application/problem+json", ...headers },
  });
}

/** Transforme n'importe quelle erreur en problem+json. Une erreur inconnue ne fuit pas. */
export function fromError(err: unknown): Response {
  if (err instanceof AppError) {
    const status = STATUS[err.code];
    const extra = { ...(err.field ? { errors: [{ field: err.field, problem: err.message }] } : {}), ...err.extra };
    const headers: HeadersInit = err.retryAfter ? { "Retry-After": String(err.retryAfter) } : {};
    return problem(status, err.message, extra, headers);
  }
  console.error(err);
  return problem(500, "une erreur inattendue s'est produite");
}

export const json = (body: unknown, status = 200, headers: HeadersInit = {}) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });

/** Qui appelle : une clé API dans Authorization, ou à défaut le cookie de session. */
export async function caller(req: Request): Promise<KeyCaller | null> {
  const auth = req.headers.get("authorization");
  const from = {
    address: req.headers.get("x-forwarded-for")?.split(",")[0].trim() || req.headers.get("x-real-ip") || undefined,
    client: req.headers.get("user-agent")?.slice(0, 200) || undefined,
  };
  if (auth) {
    const m = /^Bearer\s+(\S+)$/i.exec(auth);
    const k = m ? await authenticateKey(m[1]) : null;
    return k && { ...k, actor: { ...k.actor, ...from } };
  }
  // Le cookie ne vaut que pour lire : une écriture doit porter une clé, jamais
  // un cookie qu'un autre site pourrait faire envoyer.
  if (req.method !== "GET" && req.method !== "HEAD") return null;
  const cookie = req.headers.get("cookie")?.split(/;\s*/).find((c) => c.startsWith(COOKIE + "="));
  if (!cookie) return null;
  const s = await lookupSession(decodeURIComponent(cookie.slice(COOKIE.length + 1)));
  return s ? {
    keyId: "", organizationId: s.organizationId, permissions: [...s.permissions], actor: person(s.userId, s.email, from),
  } : null;
}

type Handler<P> = (req: Request, who: KeyCaller, params: P) => Promise<Response>;

/**
 * Enveloppe un handler : authentifie, vérifie la permission, passe les limites de
 * débit, et rend les erreurs en problem+json. operation nomme la route dans
 * COSTS (« POST /v1/monitors/[monitor_id]/checks ») quand elle coûte plus d'un jeton.
 */
export function route<P = Record<string, never>>(permission: string, h: Handler<P>, operation?: string) {
  return async (req: Request, ctx: { params: Promise<P> }): Promise<Response> => {
    await connection(); // une réponse de l'API dépend toujours de qui appelle : jamais prérendue
    try {
      const who = await caller(req);
      if (!who) return problem(401, "envoyez une clé API : Authorization: Bearer pulse_...");
      if (!who.permissions.includes(permission)) return problem(403, `il faut la permission ${permission}`);
      const a = await admit(who, operation ?? `${req.method} ${new URL(req.url).pathname}`);
      if (!a.ok) {
        return problem(429, `trop de requêtes (limite « ${a.refusedBy} ») : réessayez dans ${a.wait} s`,
          { limit: a.refusedBy }, a.headers);
      }
      const res = await h(req, who, await ctx.params);
      for (const [k, v] of Object.entries(a.headers)) res.headers.set(k, v);
      return res;
    } catch (err) {
      return fromError(err);
    }
  };
}

/** Lit un corps JSON qui doit être un objet. */
export async function body(req: Request): Promise<Record<string, unknown>> {
  if (!req.headers.get("content-type")?.includes("application/json")) {
    throw new AppError("invalid", "le corps doit être en application/json");
  }
  let b: unknown;
  try {
    b = await req.json();
  } catch {
    throw new AppError("invalid", "le corps n'est pas du JSON valide");
  }
  if (!b || typeof b !== "object" || Array.isArray(b)) throw new AppError("invalid", "le corps doit être un objet JSON");
  return b as Record<string, unknown>;
}
