import { describe, expect, it } from "vitest";
import { judge } from "../src/lib/monitor/store";
import { render, took } from "../src/lib/notify/templates";
import { MONITOR_DOWN, MONITOR_UP } from "../src/lib/notify/kinds";

const t0 = new Date("2026-12-09T10:00:00Z");
const fail = (min: number) => ({ up: false, startedAt: new Date(t0.getTime() + min * 60_000) });

describe("judge", () => {
  it("un échec isolé ne fait pas tomber le moniteur", () => {
    const s = judge({ status: "up", failures: 0, failingSince: null }, 2, fail(0));
    expect(s).toEqual({ status: "up", failures: 1, failingSince: t0 });
  });
  it("down au deuxième échec de suite, depuis le premier", () => {
    const s1 = judge({ status: "up", failures: 0, failingSince: null }, 2, fail(0));
    expect(judge(s1, 2, fail(1))).toEqual({ status: "down", failures: 2, failingSince: t0 });
  });
  it("une réussite remet tout à zéro", () => {
    expect(judge({ status: "down", failures: 4, failingSince: t0 }, 2, { up: true, startedAt: t0 }))
      .toEqual({ status: "up", failures: 0, failingSince: null });
  });
  it("confirm_after = 1 : down dès le premier échec", () => {
    expect(judge({ status: "unknown", failures: 0, failingSince: null }, 1, fail(0)).status).toBe("down");
  });
});

describe("messages", () => {
  it("un moniteur", () => {
    const m = render(MONITOR_DOWN, { org: "Acme", monitors: [{ monitorId: "x", name: "Shop", error: "la connexion a été refusée", since: t0.toISOString() }] });
    expect(m.subject).toBe("Acme : Shop est down");
    expect(m.text).toContain("La dernière a dit : la connexion a été refusée.");
    expect(m.html).toContain("Shop est down");
  });
  it("plusieurs moniteurs, dix nommés au plus", () => {
    const monitors = Array.from({ length: 12 }, (_, i) => ({ monitorId: `${i}`, name: `M${i}`, error: "e", since: t0.toISOString() }));
    const m = render(MONITOR_DOWN, { org: "Acme", monitors });
    expect(m.subject).toBe("Acme : 12 moniteurs sont down");
    expect(m.text).toContain("- M9,");
    expect(m.text).not.toContain("- M10,");
    expect(m.text).toContain("et 2 autres");
  });
  it("échappe le HTML", () => {
    const m = render(MONITOR_UP, { org: "Acme", monitors: [{ monitorId: "x", name: "<script>", downForMs: 90_000 }] });
    expect(m.html).not.toContain("<script>");
    expect(m.text).toBe("<script> répond de nouveau, après 2 minutes de panne.");
  });
  it("durées", () => {
    expect(took(45_000)).toBe("45 secondes");
    expect(took(60_000)).toBe("1 minute");
    expect(took(3_900_000)).toBe("1 heure 5 minutes");
  });
});
