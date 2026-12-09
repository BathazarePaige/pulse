-- Le Mobile Money selon la spécification Tara : trois canaux (sur le téléphone, carte,
-- page web Tara) et, pour le téléphone, le numéro (E.164 sans +), son pays et son opérateur.
ALTER TABLE mm_invoices
    ADD COLUMN channel  text NOT NULL DEFAULT 'web' CHECK (channel IN ('push', 'card', 'web')),
    ADD COLUMN phone    text,
    ADD COLUMN country  text,
    ADD COLUMN operator text;
