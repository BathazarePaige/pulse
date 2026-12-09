// Un fournisseur OpenID Connect minuscule, pour les tests : découverte, /authorize
// qui répond tout de suite, /token qui vérifie le secret et le PKCE, /jwks.
import http from "node:http";
import { createHash, randomUUID } from "node:crypto";
import { AddressInfo } from "node:net";
import { SignJWT, exportJWK, generateKeyPair } from "jose";

export interface Person { sub: string; email: string; email_verified?: boolean }

export async function startMockProvider(clientId: string, clientSecret: string, port = 0) {
  const { publicKey, privateKey } = await generateKeyPair("RS256");
  const jwk = { ...(await exportJWK(publicKey)), kid: "k1", alg: "RS256", use: "sig" };
  const codes = new Map<string, { nonce: string; challenge: string; redirect: string; who: Person }>();
  const state = { next: { sub: "u1", email: "ada@acme.test", email_verified: true } as Person, tamperNonce: false };

  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url!, issuer);
    const json = (code: number, body: unknown) => {
      res.writeHead(code, { "content-type": "application/json" });
      res.end(JSON.stringify(body));
    };
    if (url.pathname === "/.well-known/openid-configuration") {
      return json(200, {
        issuer, authorization_endpoint: `${issuer}/authorize`, token_endpoint: `${issuer}/token`,
        jwks_uri: `${issuer}/jwks`, response_types_supported: ["code"], subject_types_supported: ["public"],
        id_token_signing_alg_values_supported: ["RS256"], code_challenge_methods_supported: ["S256"],
        token_endpoint_auth_methods_supported: ["client_secret_post", "client_secret_basic"],
      });
    }
    if (url.pathname === "/jwks") return json(200, { keys: [jwk] });
    if (url.pathname === "/authorize") {
      const p = url.searchParams;
      if (p.get("client_id") !== clientId || p.get("code_challenge_method") !== "S256") return json(400, { error: "invalid_request" });
      const code = randomUUID();
      codes.set(code, { nonce: p.get("nonce")!, challenge: p.get("code_challenge")!, redirect: p.get("redirect_uri")!, who: state.next });
      const back = new URL(p.get("redirect_uri")!);
      back.searchParams.set("code", code);
      back.searchParams.set("state", p.get("state")!);
      res.writeHead(302, { location: back.href });
      return res.end();
    }
    if (url.pathname === "/token" && req.method === "POST") {
      let raw = "";
      for await (const c of req) raw += c;
      const f = new URLSearchParams(raw);
      let id = f.get("client_id"), secret = f.get("client_secret");
      const basic = req.headers.authorization?.match(/^Basic (.+)$/);
      if (basic) [id, secret] = Buffer.from(basic[1], "base64").toString().split(":").map(decodeURIComponent);
      if (id !== clientId || secret !== clientSecret) return json(401, { error: "invalid_client" });
      const c = codes.get(f.get("code") ?? "");
      codes.delete(f.get("code") ?? "");
      const challenge = createHash("sha256").update(f.get("code_verifier") ?? "").digest("base64url");
      if (!c || c.challenge !== challenge || c.redirect !== f.get("redirect_uri")) return json(400, { error: "invalid_grant" });
      const idToken = await new SignJWT({
        email: c.who.email, email_verified: c.who.email_verified ?? true,
        nonce: state.tamperNonce ? "autre" : c.nonce,
      }).setProtectedHeader({ alg: "RS256", kid: "k1" }).setIssuer(issuer).setAudience(clientId)
        .setSubject(c.who.sub).setIssuedAt().setExpirationTime("5m").sign(privateKey);
      return json(200, { access_token: "at", token_type: "Bearer", expires_in: 300, id_token: idToken });
    }
    json(404, { error: "not_found" });
  });
  await new Promise<void>((r) => server.listen(port, "127.0.0.1", r));
  const issuer = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  return { issuer, state, close: () => new Promise<void>((r) => server.close(() => r())) };
}

/** Ce que ferait un navigateur : aller à /authorize, et rapporter les paramètres du retour. */
export async function followAuthorize(authorizeUrl: string): Promise<URLSearchParams> {
  const res = await fetch(authorizeUrl, { redirect: "manual" });
  const location = res.headers.get("location");
  if (!location) throw new Error(`pas de redirection : ${res.status} ${await res.text()}`);
  return new URL(location).searchParams;
}
