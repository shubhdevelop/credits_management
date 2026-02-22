package main

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

var testUserID = "stress_user"
var isSetup = false

func setupTestServices() {
	if isSetup {
		return
	}
	ctx := context.Background()
	InitRedis(ctx, "localhost:6379")
	InitMongoDB(ctx, "mongodb://localhost:27017")
	isSetup = true
}

func resetTestState() {
	ctx := context.Background()
	rdb.FlushAll(ctx)
	db.Collection("users").Drop(ctx)
	db.Collection("transaction_logs").Drop(ctx)
	db.Collection("dirty_users").Drop(ctx)
	rdb.XGroupCreateMkStream(ctx, "tx_stream", "workers", "$")
}

// ==============================================================================
// 1. Throughput Benchmarks
// ==============================================================================

func BenchmarkValkeyAddDeduct(b *testing.B) {
	setupTestServices()
	resetTestState()
	ctx := context.Background()
	SetBalance(ctx, testUserID, 10000) // Hydrate

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var i int
		for pb.Next() {
			i++
			idempotencyKey := fmt.Sprintf("bench-valkey-%d-%d", b.N, i)
			AddCredits(ctx, testUserID, idempotencyKey+"-a", 10)
			DeductCredits(ctx, testUserID, idempotencyKey+"-d", 10)
		}
	})
	b.StopTimer()
}

func BenchmarkMongoDBAddDeduct(b *testing.B) {
	setupTestServices()
	resetTestState()
	ctx := context.Background()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			UpdateUserBalance(ctx, testUserID, 10)
			DeductCreditsDB(ctx, testUserID, 10)
		}
	})
	b.StopTimer()
}

// ==============================================================================
// 2. Concurrency Stress Tests
// ==============================================================================

func TestConcurrentTransactionsValkey(t *testing.T) {
	setupTestServices()
	resetTestState()
	ctx := context.Background()

	// Initial balance (Hydrate Cache directly)
	SetBalance(ctx, testUserID, 1000)

	var wg sync.WaitGroup
	workers := 500
	var successCount int32
	var failCount int32

	t.Logf("Starting %d concurrent deduction workers (-2 each)...", workers)
	start := time.Now()

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			idempotencyKey := fmt.Sprintf("tx-stress-%d", workerID)
			amt, status, err := DeductCredits(ctx, testUserID, idempotencyKey, 2)
			// DeductCredits returns amt (new balance), status (e.g. SUCCESS), err
			if err == nil && status == "SUCCESS" && amt >= 0 {
				atomic.AddInt32(&successCount, 1)
			} else {
				atomic.AddInt32(&failCount, 1)
			}
		}(i)
	}

	wg.Wait()
	duration := time.Since(start)

	finalBal, err := rdb.Get(ctx, "user:"+testUserID+":balance").Int()
	if err != nil && err != redis.Nil {
		t.Fatalf("Failed to fetch final balance: %v", err)
	}

	expectedBal := 1000 - (int(successCount) * 2)
	t.Logf("Finished in %v. Success: %d, Failed (Insufficient Funds): %d", duration, successCount, failCount)
	t.Logf("Expected Balance: %d, Actual Valkey Balance: %d", expectedBal, finalBal)

	if finalBal != expectedBal {
		t.Errorf("Race condition detected! Final Balance %d does not match Expected %d", finalBal, expectedBal)
	}
}

// ==============================================================================
// 3. Failover / Chaos Testing
// ==============================================================================

func TestFailoverStress(t *testing.T) {
	setupTestServices()
	resetTestState()
	ctx := context.Background()

	UpdateUserBalance(ctx, testUserID, 500)

	var wg sync.WaitGroup
	workers := 50
	var dbSuccessCount int32
	var valkeySuccessCount int32

	t.Log("Starting mixed traffic. Will abruptly destroy Redis connection mid-flight.")
	
	realRdb := rdb
	// Create a dummy broken client to swap in for failover simulation
	brokenRdb := redis.NewClient(&redis.Options{Addr: "localhost:12345"})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			
			if workerID == 25 {
				t.Log("--- INJECTING REDIS OUTAGE ---")
				rdb = brokenRdb
			}

			time.Sleep(10 * time.Millisecond) // stagger
			
			if !IsRedisAlive() {
				success, err := DeductCreditsDB(ctx, testUserID, 10)
				if err == nil && success {
					atomic.AddInt32(&dbSuccessCount, 1)
				}
			} else {
				idempotencyKey := fmt.Sprintf("tx-failover-%d", workerID)
				_, status, err := DeductCredits(ctx, testUserID, idempotencyKey, 10)
				if err == nil && status == "SUCCESS" {
					atomic.AddInt32(&valkeySuccessCount, 1)
				}
			}
		}(i)
	}

	wg.Wait()
	t.Logf("Failover complete. Valkey Processed: %d, MongoDB Processed: %d", valkeySuccessCount, dbSuccessCount)

	dbBal, _ := GetUserBalanceDB(ctx, testUserID)
	expectedRaw := 500 - (int(dbSuccessCount) * 10)
	
	t.Logf("MongoDB Persistent Final Balance (Degraded): %d (Expected starting from MongoDB base: %d)", dbBal, expectedRaw)

	// Heal the global client
	rdb = realRdb 
}
