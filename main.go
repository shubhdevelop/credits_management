package main

import (
	"context"
	"log"
	"os"

	"github.com/gin-gonic/gin"
)

func main() {
	log.Println("Initializing Credit Service...")

	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	mongoURI := os.Getenv("MONGO_URI")
	if mongoURI == "" {
		mongoURI = "mongodb://localhost:27017"
	}

	// 1. Initialize DBs
	ctx := context.Background()
	InitRedis(ctx, redisAddr)
	InitMongoDB(ctx, mongoURI)

	// 2. Start Background Workers
	go StartWriteBehindWorker(ctx)
	go StartReconciliationWorker(ctx)

	// 3. Setup HTTP API
	r := gin.Default()
	SetupRoutes(r)

	// 4. Start Server
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Listening on :%s\n", port)
	r.Run(":" + port)
}
