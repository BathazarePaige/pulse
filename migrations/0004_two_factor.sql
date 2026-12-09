-- Double authentification : un code à six chiffres d'une application
-- (TOTP, RFC 6238), ou un code de secours. Reprend 00009_two_factor du projet Go.

-- Le secret est chiffré (AES-256-GCM, clé ENCRYPTION_KEY) : une copie de la base
-- ne suffit pas à générer les codes de quelqu'un.
ALTER TABLE users
    ADD COLUMN totp_secret     bytea,        -- posé à l'inscription de l'application, chiffré
    ADD COLUMN totp_enabled_at timestamptz,  -- NULL : pas encore confirmé, ou coupé
    ADD COLUMN totp_last_step  bigint;       -- le dernier pas de 30 s utilisé : un code ne sert qu'une fois

-- Dix codes de secours par personne, gardés hashés, à usage unique.
CREATE TABLE recovery_codes (
    user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash bytea NOT NULL,
    PRIMARY KEY (user_id, code_hash)
);

-- Un mot de passe juste, qui attend son code. Cinq minutes, un seul usage.
CREATE TABLE pending_logins (
    token_hash      bytea PRIMARY KEY,
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    expires_at      timestamptz NOT NULL
);

-- Comment chaque session a été ouverte : avec ou sans second facteur.
ALTER TABLE sessions ADD COLUMN second_factor boolean NOT NULL DEFAULT false;

GRANT SELECT, INSERT, UPDATE, DELETE ON recovery_codes, pending_logins TO pulse_app;
