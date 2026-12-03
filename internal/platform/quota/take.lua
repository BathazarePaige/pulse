-- Takes one unit of an organization's quota, if it fits, and says how many
-- are used. Redis runs a script as one step: nothing else touches the key in
-- between, so two probers can never both take the last unit.
local key, now = KEYS[1], tonumber(ARGV[1])
local q = redis.call('HMGET', key, 'ends', 'included', 'hard', 'used')

-- No quota yet, or a period that has ended: we don't know, and take nothing.
if not q[1] or now >= tonumber(q[1]) then
    return {-1, 0, 0}
end

-- A hard limit, and the unit doesn't fit: no.
local included, used = tonumber(q[2]), tonumber(q[4])
if q[3] == '1' and used >= included then
    return {0, used, included}
end

-- Yes. The unit is counted, and so is the second it was taken in.
used = redis.call('HINCRBY', key, 'used', 1)
redis.call('HINCRBY', key, 'at:' .. now, 1)
return {1, used, included}
