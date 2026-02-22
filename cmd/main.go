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
		val, err := valkeyClient.Get(c, "uid:"+c.Param("userId")+":bal")
		if err != nil {
			log.Printf("error getting balance: %v", err)
		}
		if val.IsNil() {
			c.JSON(http.StatusOK, gin.H{
				"message": "Balance Retrieved succesfully",
				"balance": 0,
			})
			return
		}
		log.Printf("balance: %s", val.Value())
		c.JSON(http.StatusOK, gin.H{
			"message": "Balance Retrieved succesfully",
			"balance": val.Value(),
		})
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
		res, err := valkeyClient.Set(c, balanceKey, c.Query("amt"))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"message": "Error adding credits",
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"message": "Added succesfullly",
			"balance": res,
		})
	})
	r.POST("/inc_counter", func(c *gin.Context) {
		val, err := valkeyClient.FCallWithKeysAndArgs(
			c,
			"increment",           // function name
			[]string{"mycounter"}, // KEYS
			[]string{"5"},         // ARGV...
		)
		if err != nil {
			log.Printf("error incrementing counter: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"message": "Error incrementing counter",
			})
			return
		}

		log.Printf("counter value: %v", val)
		c.JSON(http.StatusOK, gin.H{
			"message":  "Counter incremented successfully",
			"curr_val": val,
		})
	})
	if err := r.Run(); err != nil {
		log.Fatalf("failed to run server: %v", err)
	}
}
