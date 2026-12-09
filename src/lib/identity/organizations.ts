import { invalid } from "../errors";

export const SLUG_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;

/** Vérifie le nom et le slug d'une organisation, comme validOrganization en Go. */
export function validOrganization(name: string, slug: string): { name: string; slug: string } {
  name = name.trim();
  const n = [...name].length;
  if (n < 1 || n > 100) throw invalid("le nom doit faire de 1 à 100 caractères", "organization_name");
  if (slug.length < 3 || slug.length > 40 || !SLUG_RE.test(slug)) {
    throw invalid("le slug doit faire de 3 à 40 lettres minuscules, chiffres et tirets simples", "organization_slug");
  }
  return { name, slug };
}

/** Un slug proposé à partir d'un nom : « Acme & Co » devient « acme-co ». */
export function slugify(name: string): string {
  return name
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40);
}

const EMAIL_RE = /^[^\s@<>()",;:]+@[^\s@<>()",;:]+\.[^\s@<>()",;:]+$/;

/** Une adresse email nue, en minuscules. */
export function validEmail(raw: string, field = "email"): string {
  const email = raw.trim().toLowerCase();
  if (email.length > 254 || !EMAIL_RE.test(email)) {
    throw invalid("l'email doit être une adresse comme ada@example.com", field);
  }
  return email;
}
