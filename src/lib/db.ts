import postgres from "postgres";

// Une seule connexion partagée par processus. En développement, Next recharge
// les modules : on garde le pool sur globalThis pour ne pas en ouvrir un par rechargement.
const globalForDb = globalThis as unknown as { sql?: postgres.Sql };

export const sql: postgres.Sql =
  globalForDb.sql ??
  postgres(process.env.DATABASE_URL ?? "postgres://pulse_app:app@localhost:5432/pulse", {
    max: Number(process.env.DATABASE_POOL_SIZE ?? 10),
    idle_timeout: 30,
    connect_timeout: 10,
    // Derrière PgBouncer en mode transaction (Supabase, Neon « pooled »), les requêtes
    // préparées ne survivent pas d'une transaction à l'autre : DATABASE_PREPARE=false.
    prepare: process.env.DATABASE_PREPARE !== "false",
    // Le TLS est demandé par l'URL (?sslmode=require), comme chez tous les hébergeurs.
    onnotice: () => {},
  });

if (process.env.NODE_ENV !== "production") globalForDb.sql = sql;

export type Tx = postgres.TransactionSql;

/**
 * Exécute fn dans une transaction qui travaille comme l'organisation tenantId.
 * Les politiques de Row-Level Security ne laissent voir et écrire que ses lignes.
 * C'est l'équivalent de inTenantTx dans le code Go.
 */
export async function withTenant<T>(tenantId: string, fn: (tx: Tx) => Promise<T>): Promise<T> {
  return sql.begin(async (tx) => {
    await tx`SELECT set_config('app.tenant_id', ${tenantId}, true)`;
    return fn(tx);
  }) as Promise<T>;
}

/** Exécute fn comme une personne, pour lire ses propres adhésions. */
export async function withUser<T>(userId: string, fn: (tx: Tx) => Promise<T>): Promise<T> {
  return sql.begin(async (tx) => {
    await tx`SELECT set_config('app.user_id', ${userId}, true)`;
    return fn(tx);
  }) as Promise<T>;
}

/** Le code SQLSTATE d'une violation d'unicité. */
export function isUniqueViolation(err: unknown, constraint?: string): boolean {
  const e = err as { code?: string; constraint_name?: string };
  return e?.code === "23505" && (!constraint || e.constraint_name === constraint);
}
