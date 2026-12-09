import { AppError } from "@/lib/errors";

/** Ce qu'une action de formulaire renvoie à son formulaire. */
export interface FormState {
  error?: string;
  field?: string;
  ok?: string;
  data?: Record<string, unknown>;
}

/** Exécute fn, et transforme une AppError en message pour le formulaire. Le reste remonte (redirect compris). */
export async function act(fn: () => Promise<FormState | void>): Promise<FormState> {
  try {
    return (await fn()) ?? {};
  } catch (err) {
    if (err instanceof AppError) {
      const wait = err.retryAfter ? ` (dans ${err.retryAfter} s)` : "";
      return { error: err.message + wait, field: err.field };
    }
    throw err;
  }
}

export const str = (f: FormData, k: string) => String(f.get(k) ?? "");
export const num = (f: FormData, k: string) => {
  const v = String(f.get(k) ?? "").trim();
  return v === "" ? undefined : Number(v);
};
