-- As the service, the counter itself is out of reach.
SELECT last FROM invoice_numbers;
-- A finalize takes a number, and fails.
BEGIN;
SELECT next_invoice_number() AS first_invoice;
ROLLBACK;
-- So the next invoice gets that same number. This one fails too.
BEGIN;
SELECT next_invoice_number() AS next_invoice;
ROLLBACK;
