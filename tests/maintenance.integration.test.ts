// Le ménage contre la base : partitions par jour et purge de ce qui a expiré.
import { afterAll, describe, expect, it } from "vitest";
import postgres from "postgres";
import { sql } from "../src/lib/db";
import { runMaintenance } from "../src/lib/maintenance";

const owner = postgres(process.env.MIGRATION_DATABASE_URL ?? "postgres://pulse_owner:owner@localhost:5432/pulse", { onnotice: () => {} });
afterAll(async () => { await owner.end(); await sql.end(); });

const day = (offset: number) => {
  const d = new Date();
  d.setUTCDate(d.getUTCDate() + offset);
  return d.toISOString().slice(0, 10);
};
const name = (offset: number) => `check_results_${day(offset).replace(/-/g, "")}`;

describe("ménage", () => {
  it("crée les partitions à venir et supprime celles qui ont dépassé la rétention", async () => {
    // Une vieille partition, comme si la base tournait depuis deux semaines.
    await owner.unsafe(`CREATE TABLE IF NOT EXISTS ${name(-14)} PARTITION OF check_results
      FOR VALUES FROM ('${day(-14)}') TO ('${day(-13)}')`);
    const r = await runMaintenance();
    expect(r.partitionsDropped).toBeGreaterThanOrEqual(1);
    const exists = async (n: string) =>
      (await owner`SELECT to_regclass(${n}) IS NOT NULL AS ok`)[0].ok as boolean;
    expect(await exists(name(-14))).toBe(false);
    expect(await exists(name(0))).toBe(true);
    expect(await exists(name(3))).toBe(true);
  });

  it("purge les sessions et tentatives expirées, garde les autres", async () => {
    const key = `test:${Math.random()}`;
    await sql`INSERT INTO login_attempts (key, count, expires_at) VALUES (${key + ":old"}, 1, now() - interval '1 minute'),
      (${key + ":new"}, 1, now() + interval '10 minutes')`;
    await runMaintenance();
    const left = await sql`SELECT key FROM login_attempts WHERE key LIKE ${key + "%"}`;
    expect(left.map((r) => r.key)).toEqual([key + ":new"]);
    await sql`DELETE FROM login_attempts WHERE key LIKE ${key + "%"}`;
  });

  it("pulse_app ne peut ni lire une partition directement, ni en supprimer une", async () => {
    await expect(sql.unsafe(`SELECT 1 FROM ${name(0)}`)).rejects.toThrow(/permission denied/);
    await expect(sql.unsafe(`DROP TABLE ${name(0)}`)).rejects.toThrow(/must be owner/);
    await expect(sql`SELECT maintain_check_partitions(0)`).rejects.toThrow(/keep_days/);
  });
});
