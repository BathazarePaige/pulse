import http from "node:http";
import https from "node:https";
import { isIP } from "node:net";
import { guard, guardedLookup } from "./monitor/egress";

// Un fetch pour les adresses qu'un client a tapées (l'issuer d'un SSO, plus tard
// l'URL d'un webhook) : seulement vers l'internet public, cinq secondes au plus,
// un méga-octet de réponse au plus, et aucune redirection suivie.

const TIMEOUT_MS = 5000;
const MAX_BODY = 1 << 20;

export interface GuardedInit {
  method?: string;
  headers?: HeadersInit;
  body?: string | ArrayBuffer | ArrayBufferView | ReadableStream | URLSearchParams | null;
  signal?: AbortSignal | null;
  redirect?: string;
}

export async function guardedFetch(input: string | URL | Request, init: GuardedInit = {}): Promise<Response> {
  const url = new URL(input instanceof Request ? input.url : input);
  if (url.protocol !== "https:" && url.protocol !== "http:") throw new TypeError(`protocole refusé : ${url.protocol}`);
  const host = url.hostname.replace(/^\[|\]$/g, "");
  if (isIP(host)) guard(host);

  const headers = new Headers(init.headers);
  let body: Buffer | undefined;
  if (init.body != null) {
    body = Buffer.from(await new Response(init.body as BodyInit).arrayBuffer());
    headers.set("content-length", String(body.length));
  }
  const signal = AbortSignal.any([AbortSignal.timeout(TIMEOUT_MS), ...(init.signal ? [init.signal] : [])]);
  const lib = url.protocol === "https:" ? https : http;

  return new Promise<Response>((resolve, reject) => {
    const req = lib.request(url, {
      method: init.method ?? "GET",
      headers: Object.fromEntries(headers),
      lookup: guardedLookup,
      signal,
    }, (res) => {
      const chunks: Buffer[] = [];
      let size = 0;
      res.on("data", (c: Buffer) => {
        size += c.length;
        if (size > MAX_BODY) return req.destroy(new Error("réponse trop grande"));
        chunks.push(c);
      });
      res.on("end", () => {
        const h = new Headers();
        for (const [k, v] of Object.entries(res.headers)) {
          if (Array.isArray(v)) v.forEach((x) => h.append(k, x));
          else if (v != null) h.set(k, v);
        }
        const status = res.statusCode ?? 502;
        const nobody = status === 204 || status === 304;
        resolve(new Response(nobody ? null : Buffer.concat(chunks), { status, headers: h }));
      });
      res.on("error", reject);
    });
    req.on("error", reject);
    req.end(body);
  });
}
