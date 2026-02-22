package main

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shubhdevelop/internal/cache"
)

func main() {
	// Create a Gin router with default middleware (logger and recovery)
	r := gin.Default()

	_, err := cache.ValkeyInit("valkey", 6379)
	if err != nil {
		log.Fatalf("failed to init valkey: %v", err)
	}

	r.GET("/balance/:userId", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "Balance Retrieved succesfully",
		})
	})

	r.POST("/add/:userId", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "Credits added succesfully!!",
		})
	})

	r.POST("/deduct/:userId", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "Deduction succesfull",
		})
	})
	// Start server on port 8080 (default)
	// Server will listen on 0.0.0.0:8080 (localhost:8080 on Windows)
	if err := r.Run(); err != nil {
		log.Fatalf("failed to run server: %v", err)
	}
}
