// Ce que plusieurs tests d'intégration partagent.
import postgres from "postgres";

/**
 * Lève les limites du plan gratuit pour une organisation de test, comme une exception
 * posée à la main (avec le rôle propriétaire : l'application ne peut pas en écrire).
 */
export async function unlimited(tenantId: string): Promise<void> {
  const owner = postgres(process.env.MIGRATION_DATABASE_URL!, { max: 1, onnotice: () => {} });
  try {
    await owner.begin(async (tx) => {
      await tx`SELECT set_config('app.tenant_id', ${tenantId}, true)`;
      for (const [key, value] of [["monitors", 1000], ["min_interval_seconds", 30], ["members", 1000], ["sso", 1]] as const) {
        await tx`INSERT INTO entitlement_overrides (tenant_id, key, value, reason) VALUES (${tenantId}, ${key}, ${value}, 'test')
                 ON CONFLICT (tenant_id, key) DO UPDATE SET value = excluded.value`;
      }
    });
  } finally {
    await owner.end();
  }
}

/** Pose des exceptions précises (clé → valeur) pour une organisation de test. */
export async function override(tenantId: string, values: Record<string, number>): Promise<void> {
  const owner = postgres(process.env.MIGRATION_DATABASE_URL!, { max: 1, onnotice: () => {} });
  try {
    await owner.begin(async (tx) => {
      await tx`SELECT set_config('app.tenant_id', ${tenantId}, true)`;
      for (const [key, value] of Object.entries(values)) {
        await tx`INSERT INTO entitlement_overrides (tenant_id, key, value, reason) VALUES (${tenantId}, ${key}, ${value}, 'test')
                 ON CONFLICT (tenant_id, key) DO UPDATE SET value = excluded.value`;
      }
    });
  } finally {
    await owner.end();
  }
}
