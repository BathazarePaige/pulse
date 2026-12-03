-- One token bucket, in one step: Redis runs a script whole, so every copy of
-- the gateway can take from the same bucket and never both get the last token.
-- KEYS[1] is the bucket. ARGV is its rate a second, its burst, and the cost.
local rate, burst, cost = tonumber(ARGV[1]), tonumber(ARGV[2]), tonumber(ARGV[3])

-- The time is Redis's own, in milliseconds: one clock for every gateway.
local t = redis.call('TIME')
local now = t[1] * 1000 + math.floor(t[2] / 1000)

-- A bucket we've never seen, or one that expired, is full.
local b = redis.call('HMGET', KEYS[1], 'tokens', 'at')
local tokens, at = tonumber(b[1]) or burst, tonumber(b[2]) or now

-- What has dripped back in since the last take, up to the brim.
tokens = math.min(burst, tokens + (now - at) * rate / 1000)

-- Take what the request costs, if it's there.
local allowed, wait = 0, 0
if tokens >= cost then
    allowed, tokens = 1, tokens - cost
else
    wait = math.ceil((cost - tokens) * 1000 / rate)
end

-- Write it back. It expires when it would be full again: a full bucket and
-- no bucket at all are the same thing.
local full = math.ceil((burst - tokens) * 1000 / rate)
redis.call('HSET', KEYS[1], 'tokens', tokens, 'at', now)
redis.call('PEXPIRE', KEYS[1], math.max(full, 1))
return {allowed, math.floor(tokens), wait, full}
