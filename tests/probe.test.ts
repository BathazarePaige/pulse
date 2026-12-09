import { afterAll, beforeAll, describe, expect, it } from "vitest";
import http from "node:http";
import type { AddressInfo } from "node:net";
import { check } from "../src/lib/monitor/probe";

let server: http.Server;
let base = "";
const seen: string[] = [];

beforeAll(async () => {
  process.env.ALLOW_PRIVATE_TARGETS = "1";
  server = http.createServer((req, res) => {
    seen.push(`${req.method} ${req.url}`);
    if (req.url === "/ok") return res.end("ok");
    if (req.url === "/nohead") return res.writeHead(req.method === "HEAD" ? 405 : 200).end();
    if (req.url === "/teapot") return res.writeHead(418).end();
    if (req.url === "/slow") return setTimeout(() => res.end(), 3000);
    if (req.url?.startsWith("/loop")) return res.writeHead(302, { Location: "/loop" }).end();
    if (req.url === "/hop") return res.writeHead(301, { Location: "/ok" }).end();
    res.writeHead(500).end();
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
afterAll(() => {
  server.close();
  delete process.env.ALLOW_PRIVATE_TARGETS;
});

const t = (path: string, extra = {}) => ({ url: base + path, timeoutMs: 5000, expectStatus: 0, ...extra });

describe("probe", () => {
  it("un 2xx en HEAD suffit", async () => {
    const r = await check(t("/ok"));
    expect(r).toMatchObject({ up: true, statusCode: 200, method: "HEAD", error: "" });
    expect(r.remoteAddress).toMatch(/^127\.0\.0\.1:\d+$/);
    expect(r.timings.total).toBeGreaterThan(0);
  });

  it("redemande en GET quand HEAD échoue", async () => {
    const r = await check(t("/nohead"));
    expect(r).toMatchObject({ up: true, statusCode: 200, method: "HEAD,GET" });
  });

  it("respecte le code attendu", async () => {
    expect(await check(t("/teapot"))).toMatchObject({ up: false, error: "a répondu 418, et up veut dire un 2xx" });
    expect(await check(t("/teapot", { expectStatus: 418 }))).toMatchObject({ up: true });
  });

  it("suit les redirections, jusqu'à 3", async () => {
    expect(await check(t("/hop"))).toMatchObject({ up: true, statusCode: 200 });
    expect(await check(t("/loop"))).toMatchObject({ up: false, error: "redirigé plus de 3 fois" });
  });

  it("s'arrête au délai", async () => {
    const r = await check(t("/slow", { timeoutMs: 500 }));
    expect(r.up).toBe(false);
    expect(r.error).toMatch(/^délai dépassé après 0\.\d s, avant le premier octet$/);
  });

  it("dit quand la connexion est refusée", async () => {
    const r = await check({ url: "http://127.0.0.1:1/", timeoutMs: 2000, expectStatus: 0 });
    expect(r.error).toBe("la connexion a été refusée");
  });
});

describe("probe avec la garde", () => {
  it("refuse une adresse privée", async () => {
    delete process.env.ALLOW_PRIVATE_TARGETS;
    const r = await check(t("/ok"));
    process.env.ALLOW_PRIVATE_TARGETS = "1";
    expect(r).toMatchObject({ up: false, error: "refusé : 127.0.0.1 est une adresse loopback" });
  });

  it("refuse un nom qui pointe vers une adresse privée", async () => {
    delete process.env.ALLOW_PRIVATE_TARGETS;
    const r = await check({ url: "http://localhost:1/", timeoutMs: 2000, expectStatus: 0 });
    process.env.ALLOW_PRIVATE_TARGETS = "1";
    expect(r.error).toMatch(/^refusé : .* est une adresse loopback$/);
  });
});
