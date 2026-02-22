package main

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func SetupRoutes(r *gin.Engine) {
	r.POST("/add", func(c *gin.Context) {
		var req struct {
			UserID         string `json:"user_id"`
			Amount         int    `json:"amount"`
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := c.BindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if req.IdempotencyKey == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "idempotency_key is required"})
			return
		}

		if !IsRedisAlive() {
			// Degraded Mode: Direct to DB
			err := UpdateUserBalance(c.Request.Context(), req.UserID, req.Amount)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "DB failed in degraded mode"})
				return
			}
			MarkUserDirty(c.Request.Context(), req.UserID)
			
			// Record transaction in audit log since it bypassed the stream
			LogTransactions(c.Request.Context(), []TransactionLog{
				{
					StreamID:  "degraded-" + time.Now().Format("20060102150405.000"),
					UserID:    req.UserID,
					Amount:    req.Amount,
					Type:      "add",
					TxID:      req.IdempotencyKey,
					CreatedAt: time.Now(),
				},
			})

			c.JSON(http.StatusOK, gin.H{"status": "success (degraded)", "amount": req.Amount})
			return
		}

		resultAmt, status, err := AddCredits(c.Request.Context(), req.UserID, req.IdempotencyKey, req.Amount)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if status == "CACHE_MISS" {
			// Hydration explicitly guarded by Distributed Lock
			_, err := GetOrHydrateBalance(c.Request.Context(), req.UserID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			// Retry Valkey Function
			resultAmt, status, err = AddCredits(c.Request.Context(), req.UserID, req.IdempotencyKey, req.Amount)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		}

		if status == "ALREADY_PROCESSED" {
			c.JSON(http.StatusConflict, gin.H{"error": "duplicate transaction"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"status": "success", "balance": resultAmt})
	})

	r.POST("/deduct", func(c *gin.Context) {
		var req struct {
			UserID         string `json:"user_id"`
			Amount         int    `json:"amount"`
			IdempotencyKey string `json:"idempotency_key"`
		}
		if err := c.BindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if req.IdempotencyKey == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "idempotency_key is required"})
			return
		}

		if !IsRedisAlive() {
			// Degraded Mode: Direct to DB
			success, err := DeductCreditsDB(c.Request.Context(), req.UserID, req.Amount)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			if !success {
				c.JSON(http.StatusPaymentRequired, gin.H{"error": "insufficient funds"})
				return
			}
			MarkUserDirty(c.Request.Context(), req.UserID)

			// Record transaction in audit log since it bypassed the stream
			LogTransactions(c.Request.Context(), []TransactionLog{
				{
					StreamID:  "degraded-" + time.Now().Format("20060102150405.000"),
					UserID:    req.UserID,
					Amount:    req.Amount,
					Type:      "deduct",
					TxID:      req.IdempotencyKey,
					CreatedAt: time.Now(),
				},
			})

			c.JSON(http.StatusOK, gin.H{"status": "success (degraded)"})
			return
		}

		resultAmt, status, err := DeductCredits(c.Request.Context(), req.UserID, req.IdempotencyKey, req.Amount)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if status == "CACHE_MISS" {
			// Hydration explicitly guarded by Distributed Lock
			_, err := GetOrHydrateBalance(c.Request.Context(), req.UserID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			// Retry Valkey Function
			resultAmt, status, err = DeductCredits(c.Request.Context(), req.UserID, req.IdempotencyKey, req.Amount)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		}

		if status == "ALREADY_PROCESSED" {
			c.JSON(http.StatusConflict, gin.H{"error": "duplicate transaction"})
			return
		}
		if status == "INSUFFICIENT_FUNDS" {
			c.JSON(http.StatusPaymentRequired, gin.H{"error": "insufficient funds"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"status": "success", "balance": resultAmt})
	})

	r.GET("/balance/:user_id", func(c *gin.Context) {
		userID := c.Param("user_id")

		if !IsRedisAlive() {
			balance, err := GetUserBalanceDB(c.Request.Context(), userID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusOK, gin.H{"user_id": userID, "balance": balance, "mode": "degraded"})
			return
		}

		balance, err := GetOrHydrateBalance(c.Request.Context(), userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{"user_id": userID, "balance": balance})
	})
}
