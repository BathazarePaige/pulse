import { describe, expect, it } from "vitest";
import { classify } from "../src/lib/monitor/egress";

describe("egress guard", () => {
  delete process.env.ALLOW_PRIVATE_TARGETS;
  it.each(["127.0.0.1", "10.1.2.3", "172.20.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1",
    "::1", "fe80::1", "fd00::1", "::ffff:10.0.0.1", "0.0.0.0", "224.0.0.1"])("refuse %s", (a) => {
    expect(classify(a)).not.toBeNull();
  });
  it.each(["1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"])("laisse passer %s", (a) => {
    expect(classify(a)).toBeNull();
  });
});

describe("guardedFetch", () => {
  it("refuse une adresse privée, écrite ou résolue", async () => {
    const { guardedFetch } = await import("../src/lib/guarded-fetch");
    delete process.env.ALLOW_PRIVATE_TARGETS;
    await expect(guardedFetch("https://169.254.169.254/latest/meta-data")).rejects.toThrow(/link-local/);
    await expect(guardedFetch("http://localhost:1/")).rejects.toThrow(/loopback/);
    await expect(guardedFetch("file:///etc/passwd")).rejects.toThrow(/protocole/);
  });
});
