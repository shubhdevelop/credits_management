#!lua name=CreditLib

-- The actual logic function
local function deduct_credit(keys, args)
    local balance_key = keys[1]
    local idempotency_key = keys[2]
    local stream_key = keys[3]
    
    local amount = tonumber(args[1])
    local txn_id = args[2]
    local user_id = args[3]

    -- 1. Check Idempotency
    if server.call('EXISTS', idempotency_key) == 1 then
        return {1, "ALREADY_PROCESSED"}
    end

    -- 2. Check Balance
    local balance = server.call('GET', balance_key)
    if not balance then return {-1, "CACHE_MISS"} end
    
    if tonumber(balance) < amount then
        return {-2, "INSUFFICIENT_FUNDS"}
    end

    -- 3. Execute: Decr balance, Log to Stream, Set Idempotency
    local new_balance = server.call('DECRBY', balance_key, amount)
    server.call('XADD', stream_key, '*', 'user_id', user_id, 'amount', -amount, 'type', 'deduct', 'tx_id', txn_id)
    server.call('SETEX', idempotency_key, 86400, "OK")

    return {1, new_balance}
end

-- Register the function to the library
server.register_function('DEDUCT_CREDIT', deduct_credit)

local function add_credit(keys, args)
    local balance_key = keys[1]
    local idempotency_key = keys[2]
    local stream_key = keys[3]
    
    local amount = tonumber(args[1])
    local txn_id = args[2]
    local user_id = args[3]

    -- 1. Check Idempotency
    if server.call('EXISTS', idempotency_key) == 1 then
        return {1, "ALREADY_PROCESSED"}
    end

    -- 2. Execute: Incr balance, Log to Stream, Set Idempotency
    local balance = server.call('GET', balance_key)
    if not balance then 
        return {-1, "CACHE_MISS"}
    end
    
    local new_balance = server.call('INCRBY', balance_key, amount)
    server.call('XADD', stream_key, '*', 'user_id', user_id, 'amount', amount, 'type', 'add', 'tx_id', txn_id)
    server.call('SETEX', idempotency_key, 86400, "OK")

    return {1, new_balance}
end

server.register_function('ADD_CREDIT', add_credit)
