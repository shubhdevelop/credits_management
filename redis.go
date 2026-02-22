package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
)

var rdb *redis.Client
var redisAlive bool

func InitRedis(ctx context.Context, addr string) {
	rdb = redis.NewClient(&redis.Options{
		Addr: addr,
	})

	_, err := rdb.Ping(ctx).Result()
	if err != nil {
		log.Printf("Failed to connect to Redis: %v", err)
		redisAlive = false
		return
	}
	redisAlive = true

	// Load Valkey Function
	scriptContent, err := os.ReadFile("credits.lua")
	if err != nil {
		log.Printf("WARNING: Failed to read credits.lua file: %v", err)
	} else {
		err = rdb.FunctionLoadReplace(ctx, string(scriptContent)).Err()
		if err != nil && err != redis.Nil {
			log.Printf("WARNING: Failed to load Valkey Function: %v", err)
		} else {
			log.Println("Valkey Function 'CreditLib' loaded successfully.")
		}
	}
	log.Println("Redis initialized.")
}

func IsRedisAlive() bool {
	// In a real scenario, this would be a more robust circuit breaker
	_, err := rdb.Ping(context.Background()).Result()
	redisAlive = err == nil
	return redisAlive
}

func parseFCallResult(res interface{}, err error) (int, string, error) {
	if err != nil {
		return 0, "", err
	}
	slice, ok := res.([]interface{})
	if !ok || len(slice) != 2 {
		return 0, "", nil
	}
	status, okStatus := slice[0].(int64)
	if !okStatus {
		return 0, "", nil
	}

	if status == 1 {
		if msg, okMsg := slice[1].(string); okMsg && msg == "ALREADY_PROCESSED" {
			return 0, msg, nil
		}
		if val, okVal := slice[1].(int64); okVal {
			return int(val), "SUCCESS", nil
		}
		return 0, "SUCCESS", nil
	} else if status == -1 {
		return 0, "CACHE_MISS", nil
	} else if status == -2 {
		return 0, "INSUFFICIENT_FUNDS", nil
	}
	return 0, "", nil
}

func SetBalance(ctx context.Context, userID string, amount int) error {
	balanceKey := "user:" + userID + ":balance"
	// Set a 1-hour expiry on cache to allow memory release and encourage continuous re-hydration
	return rdb.Set(ctx, balanceKey, amount, time.Hour).Err()
}

func DeductCredits(ctx context.Context, userID, idempotencyKey string, amount int) (int, string, error) {
	balanceKey := "user:" + userID + ":balance"
	idempotencyRedisKey := "tx:" + idempotencyKey
	streamKey := "tx_stream"

	keys := []string{balanceKey, idempotencyRedisKey, streamKey}
	args := []interface{}{amount, idempotencyKey, userID}

	// Use Valkey Function
	res, err := rdb.FCall(ctx, "DEDUCT_CREDIT", keys, args...).Result()
	return parseFCallResult(res, err)
}

func AddCredits(ctx context.Context, userID, idempotencyKey string, amount int) (int, string, error) {
	balanceKey := "user:" + userID + ":balance"
	idempotencyRedisKey := "tx:" + idempotencyKey
	streamKey := "tx_stream"

	keys := []string{balanceKey, idempotencyRedisKey, streamKey}
	args := []interface{}{amount, idempotencyKey, userID}

	// Use Valkey Function
	res, err := rdb.FCall(ctx, "ADD_CREDIT", keys, args...).Result()
	return parseFCallResult(res, err)
}

func GetBalance(ctx context.Context, userID string) (int, error) {
	balanceKey := "user:" + userID + ":balance"
	res, err := rdb.Get(ctx, balanceKey).Int()
	if err == redis.Nil {
		return 0, redis.Nil
	}
	return res, err
}

// GetOrHydrateBalance prevents Cache Stampedes using a Distributed Lock.
func GetOrHydrateBalance(ctx context.Context, userID string) (int, error) {
	balance, err := GetBalance(ctx, userID)
	if err == nil {
		return balance, nil
	}
	
	// Not redis.Nil means an actual connection error
	if err != redis.Nil {
		return 0, err
	}

	// CACHE MISS: Attempt to acquire short-lived distributed lock
	lockKey := "lock:hydrate:" + userID
	// 5 second lock TTL to ensure it drops if the worker crashes
	locked, err := rdb.SetNX(ctx, lockKey, "processing", 5*time.Second).Result()
	if err != nil {
		return 0, err
	}

	if locked {
		// Lock Acquired: We are responsible for fetching from DB and hydrating Redis
		defer rdb.Del(ctx, lockKey)
		
		dbBal, err := GetUserBalanceDB(ctx, userID)
		if err != nil {
			return 0, err
		}
		
		err = SetBalance(ctx, userID, dbBal)
		if err != nil {
			return 0, err
		}
		
		return dbBal, nil
		
	} else {
		// Lock Failed: Someone else is fetching the data. Sleep 100ms and recursively retry.
		time.Sleep(100 * time.Millisecond)
		return GetOrHydrateBalance(ctx, userID)
	}
}
