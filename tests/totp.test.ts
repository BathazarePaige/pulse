import { describe, expect, it } from "vitest";
import { base32, unbase32, codeAt, stepOf, otpauthUri, newSecret } from "../src/lib/identity/totp";
import { seal, open } from "../src/lib/crypt";

// Le secret des vecteurs de la RFC 6238 (annexe B), pour SHA-1 : "12345678901234567890".
const RFC = base32(Buffer.from("12345678901234567890"));

describe("totp", () => {
  it("base32 aller-retour", () => {
    const b = Buffer.from([0, 1, 2, 250, 251, 252, 253, 254, 255, 7]);
    expect(unbase32(base32(b))).toEqual(b);
    expect(RFC).toBe("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ");
    expect(newSecret()).toMatch(/^[A-Z2-7]{32}$/);
  });

  it("vecteurs RFC 6238 (6 derniers chiffres)", () => {
    const cases: [number, string][] = [
      [59, "287082"], [1111111109, "081804"], [1111111111, "050471"],
      [1234567890, "005924"], [2000000000, "279037"], [20000000000, "353130"],
    ];
    for (const [t, want] of cases) expect(codeAt(RFC, Math.floor(t / 30))).toBe(want);
  });

  it("accepte un pas d'écart, pas deux", () => {
    const now = 1111111111_000;
    const step = Math.floor(now / 30_000);
    expect(stepOf(RFC, codeAt(RFC, step), now)).toBe(step);
    expect(stepOf(RFC, codeAt(RFC, step - 1), now)).toBe(step - 1);
    expect(stepOf(RFC, codeAt(RFC, step + 1), now)).toBe(step + 1);
    expect(stepOf(RFC, codeAt(RFC, step - 2), now)).toBeNull();
    expect(stepOf(RFC, "12345", now)).toBeNull();
    expect(stepOf(RFC, "abcdef", now)).toBeNull();
  });

  it("otpauth uri", () => {
    expect(otpauthUri("ABC", "ada@acme.test")).toBe(
      "otpauth://totp/Pulse%3Aada%40acme.test?secret=ABC&issuer=Pulse&algorithm=SHA1&digits=6&period=30");
  });

  it("le secret scellé ne s'ouvre qu'avec le même contexte", () => {
    const box = seal("secret", "user-1");
    expect(open(box, "user-1")).toBe("secret");
    expect(() => open(box, "user-2")).toThrow();
  });
});
