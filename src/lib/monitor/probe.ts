import http from "node:http";
import https from "node:https";
import dns from "node:dns";
import { isIP, type LookupFunction } from "node:net";
import { performance } from "node:perf_hooks";
import { Refusal, guard, classify } from "./egress";

// Une visite à l'adresse d'un client : une requête HTTP construite exprès, qui
// dit si l'adresse répond et où le temps est passé. Port de internal/monitor/probe.

const MAX_REDIRECTS = 3; // les sauts qu'on suit avant de dire « down »
const MAX_HEADER = 64 * 1024; // octets d'en-têtes acceptés
const MAX_BODY = 1 << 20; // octets du corps lus, puis jetés
const USER_AGENT = "Pulse/1.0 (uptime check; +https://pulse.test/checks)";

export interface Target {
  url: string;
  timeoutMs: number; // pour toute la visite
  expectStatus: number; // 0 = n'importe quel 2xx
}

export interface Timings {
  dns: number; // en millisecondes
  connect: number;
  tls: number;
  firstByte: number;
  total: number;
}

export interface ProbeResult {
  startedAt: Date;
  method: "GET" | "HEAD" | "HEAD,GET";
  up: boolean;
  statusCode: number; // 0 si aucune réponse
  error: string; // pourquoi c'est down, en mots qu'un client peut lire
  remoteAddress: string;
  timings: Timings;
}

/** Visite t, et prend t.timeoutMs au plus. HEAD d'abord, et GET a le dernier mot. */
export async function check(t: Target): Promise<ProbeResult> {
  const deadline = performance.now() + t.timeoutMs;
  const head = await ask(t, "HEAD", deadline);
  // HEAD peut rendre une vérification moins chère, jamais la faire échouer :
  // tout ce qui n'est pas up est redemandé en GET. Sauf si le temps est écoulé.
  if (head.up || performance.now() >= deadline) return head;
  const get = await ask(t, "GET", deadline);
  return { ...get, method: "HEAD,GET" };
}

// N'importe quel nom peut pointer vers une adresse privée. On résout nous-mêmes,
// et on ne donne au socket qu'une adresse que la garde accepte.
const guardedLookup: LookupFunction = (hostname, options, callback) => {
  dns.lookup(hostname, { all: true }, (err, addresses) => {
    if (err) return callback(err, "", 0);
    const ok = addresses.find((a) => classify(a.address) === null);
    if (!ok) {
      const first = addresses[0];
      return callback(new Refusal(first.address, classify(first.address)!) as NodeJS.ErrnoException, "", 0);
    }
    if ((options as { all?: boolean }).all) {
      (callback as unknown as (e: null, a: dns.LookupAddress[]) => void)(null, [ok]);
    } else {
      callback(null, ok.address, ok.family);
    }
  });
};

class Visit {
  start = performance.now();
  step = "la résolution du nom";
  since = this.start;
  remote = "";
  t: Timings = { dns: 0, connect: 0, tls: 0, firstByte: 0, total: 0 };
  begin(step: string) {
    this.step = step;
    this.since = performance.now();
  }
  end(key: keyof Timings) {
    this.t[key] += performance.now() - this.since;
  }
}

class TooManyRedirects extends Error {}

async function ask(t: Target, method: "GET" | "HEAD", deadline: number): Promise<ProbeResult> {
  const v = new Visit();
  const startedAt = new Date();
  const res: ProbeResult = {
    startedAt, method, up: false, statusCode: 0, error: "", remoteAddress: "",
    timings: v.t,
  };
  let url = t.url;
  let hops = 0;
  try {
    for (;;) {
      const r = await once(url, method, v, deadline);
      res.statusCode = r.status;
      if (r.location && [301, 302, 303, 307, 308].includes(r.status)) {
        if (++hops > MAX_REDIRECTS) throw new TooManyRedirects();
        url = new URL(r.location, url).toString();
        continue;
      }
      break;
    }
  } catch (err) {
    res.error = reason(err, v, hops > 0);
  }
  v.t.total = performance.now() - v.start;
  res.remoteAddress = v.remote;
  if (!res.error) {
    if (t.expectStatus === 0 && (res.statusCode < 200 || res.statusCode > 299)) {
      res.error = `a répondu ${res.statusCode}, et up veut dire un 2xx`;
    } else if (t.expectStatus !== 0 && res.statusCode !== t.expectStatus) {
      res.error = `a répondu ${res.statusCode}, et up veut dire ${t.expectStatus}`;
    }
  }
  res.up = res.error === "";
  return res;
}

/** Une requête, sans suivre de redirection. Les durées s'ajoutent d'un saut à l'autre. */
function once(
  raw: string, method: string, v: Visit, deadline: number,
): Promise<{ status: number; location?: string }> {
  return new Promise((resolve, reject) => {
    let u: URL;
    try {
      u = new URL(raw);
      if (u.protocol !== "http:" && u.protocol !== "https:") throw new Error("scheme");
    } catch {
      return reject(new Error("bad url"));
    }
    const host = u.hostname.replace(/^\[|\]$/g, "");
    // Une adresse IP écrite telle quelle ne passe pas par la résolution : on la juge ici.
    if (isIP(host)) {
      try {
        guard(host);
      } catch (e) {
        return reject(e);
      }
    }
    const left = deadline - performance.now();
    if (left <= 0) return reject(Object.assign(new Error("timeout"), { code: "TIMEOUT" }));

    const mod = u.protocol === "https:" ? https : http;
    v.begin("la résolution du nom");
    const req = mod.request(u, {
      method,
      headers: { "User-Agent": USER_AGENT },
      // Une nouvelle connexion à chaque visite, sans proxy ni cookies : une
      // vérification voit ce que voit un nouveau visiteur.
      agent: false,
      lookup: guardedLookup,
      maxHeaderSize: MAX_HEADER,
      signal: AbortSignal.timeout(Math.ceil(left)),
    });
    req.on("socket", (s) => {
      s.on("lookup", (err) => {
        if (!err) v.end("dns");
        v.begin("l'ouverture de la connexion");
      });
      if (isIP(host)) v.begin("l'ouverture de la connexion");
      s.on("connect", () => {
        v.end("connect");
        v.remote = `${s.remoteAddress?.includes(":") ? `[${s.remoteAddress}]` : s.remoteAddress}:${s.remotePort}`;
        if (u.protocol === "https:") v.begin("la fin de la poignée de main TLS");
      });
      s.on("secureConnect", () => v.end("tls"));
    });
    req.on("finish", () => v.begin("le premier octet"));
    req.on("response", (resp) => {
      v.end("firstByte");
      v.begin("la fin du corps");
      let read = 0;
      // Ce qu'un visiteur attendrait, jusqu'à une limite. On n'en garde rien.
      resp.on("data", (chunk: Buffer) => {
        read += chunk.length;
        if (read > MAX_BODY) resp.destroy();
      });
      const done = () => resolve({ status: resp.statusCode ?? 0, location: resp.headers.location });
      resp.on("end", done);
      resp.on("close", done);
      resp.on("error", (e) => (read > MAX_BODY ? done() : reject(e)));
    });
    req.on("error", reject);
    req.end();
  });
}

const CERT_CODES = new Set([
  "CERT_HAS_EXPIRED", "DEPTH_ZERO_SELF_SIGNED_CERT", "SELF_SIGNED_CERT_IN_CHAIN",
  "UNABLE_TO_VERIFY_LEAF_SIGNATURE", "UNABLE_TO_GET_ISSUER_CERT_LOCALLY", "ERR_TLS_CERT_ALTNAME_INVALID",
  "CERT_NOT_YET_VALID", "CERT_REVOKED",
]);

/** Transforme l'erreur du client HTTP en phrase pour le client. Jamais le texte brut de Node. */
function reason(err: unknown, v: Visit, redirected: boolean): string {
  if (err instanceof TooManyRedirects) return `redirigé plus de ${MAX_REDIRECTS} fois`;
  const e = err as NodeJS.ErrnoException & { name?: string };
  let why: string;
  if (err instanceof Refusal) {
    why = `refusé : ${err.addr} est une adresse ${err.what}`;
  } else if (e.name === "TimeoutError" || e.name === "AbortError" || e.code === "TIMEOUT" || e.code === "ABORT_ERR") {
    const took = Math.round((performance.now() - v.start) / 100) / 10;
    why = `délai dépassé après ${took} s, avant ${v.step}`;
  } else if (e.code === "ENOTFOUND" || e.code === "EAI_AGAIN" || e.code === "ENODATA") {
    why = "le nom ne se résout pas";
  } else if (e.code && CERT_CODES.has(e.code)) {
    why = `le certificat TLS n'est pas valide : ${e.code}`;
  } else if (e.code === "ECONNREFUSED") {
    why = "la connexion a été refusée";
  } else if (e.code === "EHOSTUNREACH" || e.code === "ENETUNREACH") {
    why = "il n'y a pas de route vers cette adresse";
  } else if (e.code === "ECONNRESET" || e.message === "socket hang up") {
    why = "la connexion s'est fermée sans réponse";
  } else if (e.code?.startsWith("HPE_")) {
    why = "quelque chose a répondu, et ce n'était pas du HTTP";
  } else if (e.message === "bad url") {
    return "l'adresse n'est pas une adresse qu'on peut visiter";
  } else {
    why = "la requête a échoué";
    if (process.env.PROBE_DEBUG) console.error(err);
  }
  return redirected ? `après une redirection, ${why}` : why;
}
