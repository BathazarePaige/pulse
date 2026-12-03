-- The audit log anybody would write first: a table, and an INSERT next to
-- every change. A temporary table, so it's gone when this script ends.
CREATE TEMP TABLE activity (
    at     timestamptz NOT NULL DEFAULT now(),
    who    text NOT NULL,
    what   text NOT NULL
);
INSERT INTO activity (who, what) VALUES ('key pulse_deployscr', 'deleted the monitor Checkout');
SELECT to_char(at, 'HH24:MI:SS') AS at, who, what FROM activity;
-- Anyone with access to the database, a minute later:
UPDATE activity SET who = 'grace@acme.test';
SELECT to_char(at, 'HH24:MI:SS') AS at, who, what FROM activity;
