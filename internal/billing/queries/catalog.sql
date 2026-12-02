-- name: ListPrices :many
-- Every price on offer, cheapest plan first.
SELECT * FROM catalog WHERE active ORDER BY rank, interval;

-- name: GetPrice :one
-- One price, on offer or not: a subscription keeps the price it has.
SELECT * FROM catalog WHERE id = $1;

-- name: PriceOnOffer :one
SELECT * FROM catalog WHERE plan_id = $1 AND interval = $2 AND currency = $3 AND active;
