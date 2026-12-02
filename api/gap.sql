-- Invoice numbers from a sequence. The first invoice takes a number, and fails.
CREATE TEMPORARY SEQUENCE numbers;
BEGIN;
SELECT nextval('numbers') AS first_invoice;
ROLLBACK;
-- And the next invoice gets a number.
SELECT nextval('numbers') AS next_invoice;
