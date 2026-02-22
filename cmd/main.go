package main

import (
	"context"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shubhdevelop/internal/cache"
)

func main() {
	// Create a Gin router with default middleware (logger and recovery)
	r := gin.Default()

	valkeyClient, err := cache.ValkeyInit(context.Background(), "valkey", 6379)
	if err != nil {
		log.Fatalf("Failed to Initalise the valkeyClient %v", err)
	}
	err = cache.LoadValkeyScripts(context.Background(), valkeyClient)
	if err != nil {
		log.Fatalf("Failed to load the valkey scripts, %v", err)
	}
	//	uri := os.Getenv("MONGODB_URI")
	//	mongo_client, err := db.MongoDBInit(uri)

	r.GET("/balance/:userId", func(c *gin.Context) {
		balanceKey := "uid:" + c.Param("userId") + ":bal"
		res, err := cache.GetBalance(c, valkeyClient, balanceKey)
		if err != nil {
			log.Printf("error getting balance: %v", err)
		}
		switch res.Code {
		case "CACHE_MISS":
			c.JSON(http.StatusOK, gin.H{
				"message": "Cache missed rehydrade",
			})
		case "RETRIEVED":
			c.JSON(http.StatusOK, gin.H{
				"message": "User's Credit balance retrived sucessfully",
				"balance": res.Balance,
			})
		}
	})

	r.POST("/deduct/:userId", func(c *gin.Context) {
		balanceKey := "uid:" + c.Param("userId") + ":bal"
		res, err := cache.DeductCredits(c, valkeyClient, balanceKey, c.Query("iKey"), "userCreditsEvents", c.Query("amt"), c.Query("txnId"), c.Param("userId"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"message": "Error adding credits",
			})
			return
		}
		switch res.Code {
		case "CACHE_MISS":
			c.JSON(http.StatusOK, gin.H{
				"message": "Cache missed rehydrade",
			})
		case "ALREADY_PROCESSED":
			c.JSON(http.StatusOK, gin.H{
				"message": "transaction Already processesed",
			})
		case "INSUFFICIENT_BALANCE":
			c.JSON(http.StatusOK, gin.H{
				"message": "Insufficeint balance in account",
			})
		case "DEDUCTED":
			c.JSON(http.StatusOK, gin.H{
				"message": "Credits deducted succesfully!!",
			})
		}
	})

	r.POST("/add/:userId", func(c *gin.Context) {
		balanceKey := "uid:" + c.Param("userId") + ":bal"
		res, err := cache.AddCredits(c, valkeyClient, balanceKey, c.Query("iKey"), "userCreditsEvents", c.Query("amt"), c.Query("txnId"), c.Param("userId"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"message": "Error adding credits",
			})
			return
		}
		switch res.Code {
		case "CACHE_MISS":
			c.JSON(http.StatusOK, gin.H{
				"message": "Cache missed rehydrade",
			})
		case "ALREADY_PROCESSED":
			c.JSON(http.StatusOK, gin.H{
				"message": "Credits Add transaction Already processesed",
			})
		case "ALLOTED":
			c.JSON(http.StatusOK, gin.H{
				"message": "Credits Alloted succesfully!!",
			})
		}
	})

	if err := r.Run(); err != nil {
		log.Fatalf("failed to run server: %v", err)
	}
}
