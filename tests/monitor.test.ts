import { describe, expect, it } from "vitest";
import { validSettings } from "../src/lib/monitor/monitor";

describe("validSettings", () => {
  const base = { name: " Shop ", url: "https://shop.acme.test/health#top" };

  it("remplit les valeurs par défaut et nettoie", () => {
    expect(validSettings(base)).toEqual({
      name: "Shop", url: "https://shop.acme.test/health", intervalSeconds: 60, timeoutSeconds: 10, expectedStatus: 0, confirmAfter: 2,
    });
  });

  it.each([
    [{ name: "" }, "name"],
    [{ name: "x".repeat(101) }, "name"],
    [{ url: "ftp://x.test" }, "url"],
    [{ url: "pas une url" }, "url"],
    [{ url: "https://ada:secret@x.test" }, "url"],
    [{ intervalSeconds: 29 }, "interval_seconds"],
    [{ intervalSeconds: 86401 }, "interval_seconds"],
    [{ timeoutSeconds: 21 }, "timeout_seconds"],
    [{ expectedStatus: 99 }, "expected_status"],
    [{ expectedStatus: 600 }, "expected_status"],
  ])("refuse %o", (change, field) => {
    expect(() => validSettings({ ...base, ...change })).toThrow(expect.objectContaining({ field }));
  });
});
