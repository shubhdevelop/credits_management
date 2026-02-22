package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
)

var testRouter *gin.Engine

func setupIntegrationTest() {
	gin.SetMode(gin.TestMode)
	testRouter = gin.Default()
	SetupRoutes(testRouter)
	
	setupTestServices() // from stress_bench_test.go
	resetTestState()    // clear out DB and Redis
}

func performRequest(r http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	req, _ := http.NewRequest(method, path, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestIntegration_AddEndpoint(t *testing.T) {
	setupIntegrationTest()
	userID := "int_test_add_user"

	//---------------------------------------------------------
	// TestCase 1: Invalid Format
	w := performRequest(testRouter, "POST", "/add", []byte(`invalid_json`))
	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for bad JSON, got %d", w.Code)
	}

	//---------------------------------------------------------
	// TestCase 2: Missing Idempotency Key
	missingKeyBody := []byte(`{"user_id":"` + userID + `", "amount":50}`)
	w = performRequest(testRouter, "POST", "/add", missingKeyBody)
	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for missing idempotency key, got %d", w.Code)
	}

	//---------------------------------------------------------
	// TestCase 3: Cache Miss (Hydration Event)
	// We haven't touched this user yet, so Redis has no balance.
	// ADD_CREDIT FCALL will return -1, API scales to DB safely, hydrates 0, and retries.
	validBody := []byte(`{"user_id":"` + userID + `", "amount":100, "idempotency_key":"add-tx-1"}`)
	w = performRequest(testRouter, "POST", "/add", validBody)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 on initial cache miss add, got %d. Body: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["balance"].(float64) != 100 {
		t.Errorf("Expected balance 100, got %v", resp["balance"])
	}

	//---------------------------------------------------------
	// TestCase 4: Cache Hit (Normal Operation)
	validBody2 := []byte(`{"user_id":"` + userID + `", "amount":50, "idempotency_key":"add-tx-2"}`)
	w = performRequest(testRouter, "POST", "/add", validBody2)
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["balance"].(float64) != 150 {
		t.Errorf("Expected balance 150, got %v", resp["balance"])
	}

	//---------------------------------------------------------
	// TestCase 5: Duplicate Idempotency Key (Conflict)
	w = performRequest(testRouter, "POST", "/add", validBody2)
	if w.Code != http.StatusConflict {
		t.Errorf("Expected 409 Conflict for duplicate tx, got %d", w.Code)
	}

	//---------------------------------------------------------
	// TestCase 6: Degraded Mode Fallback
	InitRedis(context.Background(), "localhost:12345") // Break Redis intentionally
	
	degradedBody := []byte(`{"user_id":"` + userID + `", "amount":50, "idempotency_key":"add-tx-3"}`)
	w = performRequest(testRouter, "POST", "/add", degradedBody)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 in Degraded Mode, got %d. Body: %s", w.Code, w.Body.String())
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["status"] != "success (degraded)" {
		t.Errorf("Expected 'success (degraded)', got %v", resp["status"])
	}
	
	// Restore Redis
	InitRedis(context.Background(), "localhost:6379")
}


func TestIntegration_DeductEndpoint(t *testing.T) {
	setupIntegrationTest()
	userID := "int_test_deduct_user"

	// First add 100 credits to test against
	SetBalance(context.Background(), userID, 100)

	//---------------------------------------------------------
	// TestCase 1: Valid Deduction
	validBody := []byte(`{"user_id":"` + userID + `", "amount":30, "idempotency_key":"deduct-tx-1"}`)
	w := performRequest(testRouter, "POST", "/deduct", validBody)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 for valid deduction, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["balance"].(float64) != 70 {
		t.Errorf("Expected balance 70, got %v", resp["balance"])
	}

	//---------------------------------------------------------
	// TestCase 2: Duplicate Deduction
	w = performRequest(testRouter, "POST", "/deduct", validBody)
	if w.Code != http.StatusConflict {
		t.Errorf("Expected 409 Conflict for duplicate tx, got %d", w.Code)
	}

	//---------------------------------------------------------
	// TestCase 3: Insufficient Funds
	insufficientBody := []byte(`{"user_id":"` + userID + `", "amount":100, "idempotency_key":"deduct-tx-2"}`)
	w = performRequest(testRouter, "POST", "/deduct", insufficientBody)
	if w.Code != http.StatusPaymentRequired {
		t.Errorf("Expected 402 Payment Required for insufficient funds, got %d", w.Code)
	}

	//---------------------------------------------------------
	// TestCase 4: Cache Miss (Hydration Event)
	// Clear the cache manually to force a miss
	rdb.Del(context.Background(), "user:"+userID+":balance")
	
	// Ensure DB has some balance to hydrate
	UpdateUserBalance(context.Background(), userID, 70) // Match what should have been synced

	missBody := []byte(`{"user_id":"` + userID + `", "amount":10, "idempotency_key":"deduct-tx-3"}`)
	w = performRequest(testRouter, "POST", "/deduct", missBody)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 after cache miss hydration, got %d. Body: %s", w.Code, w.Body.String())
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["balance"].(float64) != 60 {
		t.Errorf("Expected hydrated balance 60, got %v", resp["balance"])
	}

	//---------------------------------------------------------
	// TestCase 5: Degraded Mode Fallback (Insufficient Funds DB)
	InitRedis(context.Background(), "localhost:12345") // Break Redis
	
	degradedInsuffBody := []byte(`{"user_id":"` + userID + `", "amount":500, "idempotency_key":"deduct-tx-4"}`)
	w = performRequest(testRouter, "POST", "/deduct", degradedInsuffBody)
	if w.Code != http.StatusPaymentRequired {
		t.Errorf("Expected 402 Payment Required in Degraded Mode, got %d", w.Code)
	}

	//---------------------------------------------------------
	// TestCase 6: Degraded Mode Fallback (Success DB)
	degradedSuccBody := []byte(`{"user_id":"` + userID + `", "amount":10, "idempotency_key":"deduct-tx-5"}`)
	w = performRequest(testRouter, "POST", "/deduct", degradedSuccBody)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 Success in Degraded Mode, got %d", w.Code)
	}
	
	// Restore Redis
	InitRedis(context.Background(), "localhost:6379")
}


func TestIntegration_BalanceEndpoint(t *testing.T) {
	setupIntegrationTest()
	userID := "int_test_balance_user"

	//---------------------------------------------------------
	// TestCase 1: Cache Miss (Hydration Event) -> returns 0 initially
	w := performRequest(testRouter, "GET", "/balance/"+userID, nil)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["balance"].(float64) != 0 {
		t.Errorf("Expected hydrated balance 0, got %v", resp["balance"])
	}

	//---------------------------------------------------------
	// TestCase 2: Cache Hit
	// Let's add some money
	SetBalance(context.Background(), userID, 500)
	w = performRequest(testRouter, "GET", "/balance/"+userID, nil)
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["balance"].(float64) != 500 {
		t.Errorf("Expected balance 500, got %v", resp["balance"])
	}

	//---------------------------------------------------------
	// TestCase 3: Degraded Mode
	InitRedis(context.Background(), "localhost:12345") // Break Redis
	UpdateUserBalance(context.Background(), userID, 100) // Ensure DB has something
	
	w = performRequest(testRouter, "GET", "/balance/"+userID, nil)
	if w.Code != http.StatusOK {
		t.Errorf("Expected 200 in Degraded Mode, got %d", w.Code)
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["mode"] != "degraded" {
		t.Errorf("Expected degraded mode flag, got %v", resp["mode"])
	}
	// Note: Because we used UpdateUserBalance safely, it adds 100 to the 0 base. 
	if resp["balance"].(float64) != 100 {
		t.Errorf("Expected degraded balance 100, got %v", resp["balance"])
	}

	// Restore Redis
	InitRedis(context.Background(), "localhost:6379")
}

func TestIntegration_Worker_NormalBatch(t *testing.T) {
	setupIntegrationTest()
	userID := "int_test_worker_user"

	// 1. Make an API call to add funds directly to Stream via Valkey
	validBody := []byte(`{"user_id":"` + userID + `", "amount":500, "idempotency_key":"worker-add-1"}`)
	w := performRequest(testRouter, "POST", "/add", validBody)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", w.Code)
	}

	// 2. Start Write-Behind Worker in background
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	
	go StartWriteBehindWorker(ctx)

	// Wait for worker to consume stream and write DB
	time.Sleep(2 * time.Second)

	// 3. Verify DB State accurately reflects the 500
	dbBal, err := GetUserBalanceDB(context.Background(), userID)
	if err != nil {
		t.Fatalf("Failed to fetch DB balance: %v", err)
	}
	if dbBal != 500 {
		t.Errorf("Expected DB Balance to be 500, got %d", dbBal)
	}

	// 4. Verify Transaction Logs contain the raw event
	collection := db.Collection("transaction_logs")
	var logs []TransactionLog
	cursor, _ := collection.Find(context.Background(), bson.M{"user_id": userID})
	cursor.All(context.Background(), &logs)
	
	if len(logs) != 1 {
		t.Errorf("Expected 1 transaction log, got %d", len(logs))
	} else if logs[0].Amount != 500 || logs[0].TxID != "worker-add-1" {
		t.Errorf("Log entry mismatch: %+v", logs[0])
	}
}

func TestIntegration_Worker_DirtyReconciliation(t *testing.T) {
	setupIntegrationTest()
	userID := "int_test_dirty_user"

	// 1. Force Degraded Mode
	InitRedis(context.Background(), "localhost:12345")
	
	validBody := []byte(`{"user_id":"` + userID + `", "amount":300, "idempotency_key":"dirty-add-1"}`)
	w := performRequest(testRouter, "POST", "/add", validBody)
	if w.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", w.Code)
	}
	
	// Check that user is in dirty_users
	collection := db.Collection("dirty_users")
	count, _ := collection.CountDocuments(context.Background(), bson.M{"user_id": userID})
	if count == 0 {
		t.Errorf("Expected user to be in dirty_users collection due to degraded mode operation")
	}

	// Restore Redis so reconciliation can actually reach it
	InitRedis(context.Background(), "localhost:6379")
	
	// Let's set a fake stale cache in Redis simulating split brain
	SetBalance(context.Background(), userID, 9999)

	// 2. Start Reconciliation Worker
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	
	go StartReconciliationWorker(ctx)

	// Wait for ticker (5s) to fire
	time.Sleep(6 * time.Second)

	// 3. Verify Dirty User is cleared from MongoDB
	count, _ = collection.CountDocuments(context.Background(), bson.M{"user_id": userID})
	if count != 0 {
		t.Errorf("Expected user to be cleared from dirty_users collection")
	}

	// 4. Verify Redis Cache was actively evicted to prevent reading the 9999 stale data
	bal, err := GetBalance(context.Background(), userID)
	if err != redis.Nil {
		t.Errorf("Expected cache to be evicted (redis.Nil), got balance %d, err: %v", bal, err)
	}
}
