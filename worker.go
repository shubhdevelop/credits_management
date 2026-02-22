package main

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

func StartWriteBehindWorker(ctx context.Context) {
	log.Println("Starting Write-Behind Worker...")
	streamKey := "tx_stream"
	groupName := "workers"
	consumerName := "worker-1"

	// Create consumer group if it doesn't exist
	err := rdb.XGroupCreateMkStream(ctx, streamKey, groupName, "$").Err()
	if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
		log.Fatalf("Failed to create consumer group: %v", err)
	}

	for {
		// Read entries from stream
		entries, err := rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    groupName,
			Consumer: consumerName,
			Streams:  []string{streamKey, ">"},
			Count:    10, // Batch size
			Block:    2 * time.Second,
			NoAck:    false,
		}).Result()

		if err != nil {
			if err == redis.Nil {
				continue // No new messages
			}
			log.Printf("Error reading stream: %v", err)
			time.Sleep(1 * time.Second)
			continue
		}

		userBatches := make(map[string]*UserBatch)
		var messageIDs []string
		var txLogs []TransactionLog

		for _, stream := range entries {
			for _, message := range stream.Messages {
				userID, _ := message.Values["user_id"].(string)
				amountStr, _ := message.Values["amount"].(string)
				amount, _ := strconv.Atoi(amountStr)
				txType, _ := message.Values["type"].(string)
				txID, _ := message.Values["tx_id"].(string)

				logEntry := TransactionLog{
					StreamID:  message.ID,
					UserID:    userID,
					Amount:    amount,
					Type:      txType,
					TxID:      txID,
					CreatedAt: time.Now(),
				}
				txLogs = append(txLogs, logEntry)

				if txType == "deduct" {
					amount = -amount
				}

				if _, exists := userBatches[userID]; !exists {
					userBatches[userID] = &UserBatch{}
				}
				userBatches[userID].Amount += amount
				
				// Stream IDs are like 1518951480106-0 (timestamp-seq). String comparison works well.
				if message.ID > userBatches[userID].HighestMsgID {
					userBatches[userID].HighestMsgID = message.ID
				}
				
				messageIDs = append(messageIDs, message.ID)
			}
		}

		if len(txLogs) > 0 {
			err := LogTransactions(ctx, txLogs)
			if err != nil {
				log.Printf("Failed to log transactions: %v", err)
			}
		}

		if len(userBatches) > 0 {
			err := BulkUpdateUserBalances(ctx, userBatches)
			if err != nil {
				log.Printf("Failed to bulk update MongoDB: %v", err)
				continue
			}

			if len(messageIDs) > 0 {
				rdb.XAck(ctx, streamKey, groupName, messageIDs...)
			}
		}
	}
}

func StartReconciliationWorker(ctx context.Context) {
	log.Println("Starting Reconciliation Worker...")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if IsRedisAlive() {
				userIDs, err := GetAndClearDirtyUsers(ctx)
				if err != nil {
					log.Printf("Failed to get dirty users: %v", err)
					continue
				}
				if len(userIDs) > 0 {
					log.Printf("Reconciling (evicting cache for) %d users...", len(userIDs))
					for _, userID := range userIDs {
						balanceKey := "user:" + userID + ":balance"
						rdb.Del(ctx, balanceKey)
					}
				}
			}
		}
	}
}
