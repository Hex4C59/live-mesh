-- Both keys share one hash slot. The zero sentinel keeps an empty ZSET
-- distinguishable from an evicted one. Only positive heat can rank.
local z, meta = KEYS[1], KEYS[2]
local start, deadline, known, op = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
local function bad() return redis.error_reply('unavailable') end
local now = redis.call('TIME')
if now[1]*1000 + math.floor(now[2]/1000) >= tonumber(deadline) then return bad() end
local count = redis.call('EXISTS', z, meta)
if count == 0 and known == '0' then
    redis.call('HSET', meta, 'start', start, 'state', 'writing', 'rows', '0')
    redis.call('PEXPIREAT', meta, deadline)
    redis.call('ZADD', z, 0, '_')
    redis.call('PEXPIREAT', z, deadline)
    redis.call('HSET', meta, 'state', 'ok')
elseif count ~= 2 then
    return bad()
end
local n = tonumber(redis.call('HGET', meta, 'rows'))
if not n or redis.call('HGET', meta, 'start') ~= start or
   redis.call('HGET', meta, 'state') ~= 'ok' or
   redis.call('PEXPIRETIME', z) ~= tonumber(deadline) or
   redis.call('PEXPIRETIME', meta) ~= tonumber(deadline) or
   redis.call('HLEN', meta) ~= 3 + 2*n or redis.call('ZCARD', z) ~= n+1 or
   redis.call('ZSCORE', z, '_') ~= '0' then return bad() end

local MAX = 9007199254740991
local function integer(s)
    local x = tonumber(s)
    return x and x>0 and x<=MAX and math.floor(x)==x
end
local function valid(key, negative)
    local score = redis.call('HGET', meta, 'score:'..key)
    local seq = redis.call('HGET', meta, 'seq:'..key)
    return integer(score) and integer(seq) and tonumber(score)==-tonumber(negative)
end
if op == 'write' then
    local key, seq, delta = ARGV[5], ARGV[6], ARGV[7]
    if not integer(seq) or not integer(delta) then return bad() end
    local prev = redis.call('ZSCORE', z, key)
    if prev then
        if not valid(key,prev) then return bad() end
        if tonumber(redis.call('HGET',meta,'seq:'..key)) >= tonumber(seq) then return {'ok'} end
    elseif redis.call('HEXISTS',meta,'score:'..key)==1 or redis.call('HEXISTS',meta,'seq:'..key)==1 then
        return bad()
    end
    local value = tonumber(delta) - tonumber(prev or '0')
    if value>MAX then return bad() end
    local text = string.format('%.0f',value)
    redis.call('HSET',meta,'state','writing')
    redis.call('ZADD',z,'-'..text,key)
    if not prev then redis.call('HINCRBY',meta,'rows',1) end
    redis.call('HSET',meta,'seq:'..key,seq,'score:'..key,text,'state','ok')
    return {'ok'}
end
if op ~= 'read' then return bad() end
local eligible, result = {}, {'ok'}
for i=6,#ARGV do eligible[ARGV[i]]=true end
local ranked = redis.call('ZRANGE', z, 0, -1, 'WITHSCORES')
local limit = tonumber(ARGV[5])
for i=1,#ranked,2 do
    local key, negative = ranked[i], ranked[i+1]
    if key ~= '_' then
        if not valid(key,negative) then return bad() end
        if eligible[key] and #result < 1 + 2*limit then
            table.insert(result,key)
            table.insert(result,redis.call('HGET',meta,'score:'..key))
        end
    end
end
return result
