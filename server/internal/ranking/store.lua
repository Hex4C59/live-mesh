-- One writer sequence per broadcast. Both keys share a cluster hash tag.
local scores, meta = KEYS[1], KEYS[2]
local op, owner, started, ttl = ARGV[1], ARGV[2], ARGV[3], tonumber(ARGV[4])
local function integer(v)
    local n = tonumber(v)
    assert(n and n >= 0 and n <= 9007199254740991 and n == math.floor(n), 'bad integer')
    return n
end
local function decimal(n) return string.format('%.0f', n) end
local function viewer(name) return name == 'B' or name == 'C' end
if op == 'init' and redis.call('EXISTS', meta) == 0 then
    assert(redis.call('EXISTS', scores) == 0, 'orphan scores')
    redis.call('HSET', meta, 'owner', owner, 'started', started, 'state', 'ready',
        'seq', '0', 'asof', started, 'total', '0', 'deadline', '0')
    redis.call('PEXPIRE', meta, ttl)
    return {'created'}
end
local m = redis.call('HMGET', meta, 'owner', 'started', 'state', 'seq', 'asof', 'total', 'deadline')
assert(m[1] == owner and m[2] == started and m[3] == 'ready', 'wrong binding or incomplete write')
local seq, asof, total, deadline = integer(m[4]), integer(m[5]), integer(m[6]), integer(m[7])
assert(asof >= integer(started) and ((seq == 0) == (total == 0)), 'bad version')
local now = redis.call('TIME')
local ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
assert(deadline == 0 or deadline > ms, 'expired')
-- There are only two eligible actors. Validate the whole bounded set, including the tail.
assert(redis.call('ZCARD', scores) <= 2, 'oversize')
local top = redis.call('ZRANGE', scores, 0, -1, 'WITHSCORES')
local points, sum = {}, 0
for i = 1, #top, 2 do
    local user, value = top[i], integer(-tonumber(top[i+1]))
    assert(viewer(user) and value > 0, 'bad viewer')
    points[user], sum = value, sum + value
end
assert(sum == total, 'inconsistent scores')
if op == 'read' then
    local user, limit = ARGV[5], tonumber(ARGV[6])
    local rank = redis.call('ZRANK', scores, user)
    local result = {m[4], m[5], m[6], rank and tostring(rank+1) or '', rank and decimal(points[user]) or ''}
    for i = 1, math.min(#top, limit*2), 2 do
        table.insert(result, top[i])
        table.insert(result, decimal(points[top[i]]))
    end
    return result
end
if op == 'init' then return {'owned'} end
if op == 'write' then
    local nextseq, stamp = integer(ARGV[5]), integer(ARGV[6])
    if nextseq <= seq then return {'replay'} end
    assert(deadline == 0 and stamp >= asof, 'sealed or out of order')
    local values = {}
    for i = 7, #ARGV, 2 do
        local user, delta = ARGV[i], integer(ARGV[i+1])
        assert(viewer(user) and delta > 0, 'bad delta')
        total = integer(total + delta)
        table.insert(values, decimal(-((points[user] or 0) + delta)))
        table.insert(values, user)
    end
    -- Redis scripts do not roll back runtime errors. Leave an unreadable marker on failure.
    redis.call('HSET', meta, 'state', 'writing')
    redis.call('ZADD', scores, unpack(values))
    redis.call('HSET', meta, 'seq', ARGV[5], 'asof', ARGV[6], 'total', decimal(total))
elseif op == 'expire' then
    local until_ms = integer(ARGV[5])
    if deadline == 0 and until_ms > 0 then
        deadline = until_ms
        redis.call('HSET', meta, 'deadline', ARGV[5])
    end
else
    return redis.error_reply('unknown operation')
end
local expiry = deadline > 0 and deadline or (ms + ttl)
redis.call('PEXPIREAT', scores, decimal(expiry))
redis.call('PEXPIREAT', meta, decimal(expiry))
if op == 'write' then redis.call('HSET', meta, 'state', 'ready') end
return {'ok'}
