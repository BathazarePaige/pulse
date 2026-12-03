-- +goose Up
-- The emails identity asks us to send, each with a secret link in it. They
-- belong to a person, not to an organization, so there's no tenant. The
-- message is kept until it's sent, or until its link expires, and then it's
-- gone: the row stays, to say what happened, with no link left in it.
CREATE TABLE account_emails (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    kind       text NOT NULL,
    address    text NOT NULL,
    subject    text,
    html       text,
    body       text,
    expires_at timestamptz NOT NULL,
    status     text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'failed')),
    attempts   integer NOT NULL DEFAULT 0,
    due_at     timestamptz NOT NULL DEFAULT now(),
    error      text,
    sent_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX account_emails_due_idx ON account_emails (due_at) WHERE status = 'queued';

-- +goose Down
DROP TABLE account_emails;
