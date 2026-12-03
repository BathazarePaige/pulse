-- Sets an organization's quota for its period: what the meter counted up to
-- since, plus what was taken after it. It's one step, so no take is lost.
local key = KEYS[1]
local start, ends, included, hard = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
local counted, since, expire = tonumber(ARGV[5]), tonumber(ARGV[6]), ARGV[7]

-- A counter we lost starts from nothing, and so does a new period.
local was = -1
if redis.call('HGET', key, 'start') == start then
    was = tonumber(redis.call('HGET', key, 'used'))
else
    redis.call('DEL', key)
end

-- Takes since since are what the meter can't have counted yet. Older
-- seconds are in its count, so they go.
local recent = 0
for _, field in ipairs(redis.call('HKEYS', key)) do
    local at = tonumber(string.match(field, '^at:(%d+)$'))
    if at and at >= since then
        recent = recent + tonumber(redis.call('HGET', key, field))
    elseif at then
        redis.call('HDEL', key, field)
    end
end

local used = counted + recent
redis.call('HSET', key, 'start', start, 'ends', ends, 'included', included, 'hard', hard, 'used', used)
redis.call('EXPIREAT', key, expire)
return {was, used}
