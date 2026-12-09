// Les erreurs que l'application sait expliquer. Chacune porte un code qui
// devient un statut HTTP dans l'API publique, et un message lisible dans l'interface.

export type ErrorCode =
  | "invalid"
  | "unauthenticated"
  | "forbidden"
  | "not_found"
  | "conflict"
  | "too_many"
  | "unavailable"
  | "payment_required";

export class AppError extends Error {
  constructor(
    public code: ErrorCode,
    message: string,
    public field?: string,
    public retryAfter?: number,
    public extra?: Record<string, unknown>, // des champs de plus pour le problem+json
  ) {
    super(message);
  }
}

export const invalid = (message: string, field?: string) => new AppError("invalid", message, field);
export const notFound = (message: string) => new AppError("not_found", message);
export const conflict = (message: string) => new AppError("conflict", message);
export const forbidden = (message: string) => new AppError("forbidden", message);

export const STATUS: Record<ErrorCode, number> = {
  invalid: 400,
  unauthenticated: 401,
  forbidden: 403,
  not_found: 404,
  conflict: 409,
  too_many: 429,
  unavailable: 503,
  payment_required: 402,
};
