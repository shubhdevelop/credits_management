# Architecture Diagrams

## System Component Diagram (Flowchart)

```mermaid
graph TD
    Client((Client)) --> API[API Server]
    API -- "Fast Path (Add/Deduct/Balance)" --> Redis[(Redis/Valkey)]
    API -. "Degraded Mode (Redis Down)" .-> Mongo[(MongoDB)]
    
    API -. "Cache Miss (Get True Balance)" .-> Mongo
    API -. "Hydrates Cache" .-> Redis
    
    subgraph Background Workers
        WBW[Write-Behind Worker]
        RW[Reconciliation Worker]
    end
    
    Redis -- "tx_stream" --> WBW
    WBW -- "Batch Updates & Logs" --> Mongo
    
    RW -. "Polls dirty_users" .-> Mongo
    RW -. "Evicts Stale Cache" .-> Redis
```

## 1. Credit Addition & Deduction (Sequence Diagram)
This diagram covers standard requests and the Write-Behind synchronization.

```mermaid
sequenceDiagram
    participant Client
    participant API
    participant Redis
    participant Worker as Write-Behind Worker
    participant DB as MongoDB

    Client->>API: POST /add or /deduct
    API->>Redis: FCALL (ADD_CREDIT or DEDUCT_CREDIT)
    
    alt Successfully Processed
        Redis-->>API: SUCCESS (New Balance)
        API-->>Client: 200 OK (status: success)
        
        Note over Redis, Worker: Asynchronous Write-Behind
        Redis->>Worker: Stream Event (tx_stream)
        Worker->>DB: Log to transaction_logs
        Worker->>DB: BulkUpdateUserBalances (Optimistic Lock)
        Worker->>Redis: XACK (Acknowledge)
    else Idempotency Hit
        Redis-->>API: ALREADY_PROCESSED
        API-->>Client: 409 Conflict
    else Insufficient Funds (Deduct Only)
        Redis-->>API: INSUFFICIENT_FUNDS
        API-->>Client: 402 Payment Required
    end
```

## 2. Get Balance & Cache Warming (Sequence Diagram)
This diagram details what happens when a user's balance is checked, including the cache miss and hydration flow.

```mermaid
sequenceDiagram
    participant Client
    participant API
    participant Redis
    participant DB as MongoDB

    Client->>API: GET /balance/:user_id or Add/Deduct
    API->>Redis: GET balance (or FCALL)
    
    alt Cache Hit
        Redis-->>API: Balance
        API-->>Client: 200 OK
    else Cache Miss (redis.Nil or -1)
        Redis-->>API: Cache Miss
        Note over API, DB: Hydration Flow Initiated
        API->>DB: FindOne (Get true balance)
        DB-->>API: Balance (e.g., 500)
        API->>Redis: SET user:id:balance 500
        
        alt Was Add/Deduct
            API->>Redis: Retry FCALL with hydrated cache
            Redis-->>API: SUCCESS
        end
        API-->>Client: 200 OK
    end
```

## 3. Degraded Mode & Reconciliation (Sequence Diagram)
This covers the circuit breaker when Redis fails, and how the system heals itself when Redis returns.

```mermaid
sequenceDiagram
    participant Client
    participant API
    participant Redis
    participant DB as MongoDB
    participant Recon as Reconciliation Worker

    Note over API, Redis: Redis connection drops (Circuit Breaker trips)
    
    Client->>API: POST /add or /deduct
    API-xRedis: Ping fails (IsRedisAlive = false)
    
    Note over API, DB: Degraded Mode
    API->>DB: UpdateOne (Direct Balance Change)
    API->>DB: MarkUserDirty (Add to dirty_users)
    DB-->>API: Success
    API-->>Client: 200 OK (status: success (degraded))
    
    Note over API, Redis: Redis Recovers
    
    loop Every 5 seconds
        Recon->>Redis: Ping (IsRedisAlive = true)
        Recon->>DB: GetAndClearDirtyUsers()
        DB-->>Recon: List of UserIDs (e.g., User A, User B)
        
        opt Has Dirty Users
            Recon->>Redis: DEL user:A:balance, user:B:balance
            Note over Recon, Redis: Forces Cache Miss for next API call
        end
    end
    
    Note over Client, DB: Next request triggers Cache Warming (Diagram 2)
```
