package main

import (
	"context"
	"log"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var mongoClient *mongo.Client
var db *mongo.Database

func InitMongoDB(ctx context.Context, uri string) {
	clientOptions := options.Client().ApplyURI(uri)
	client, err := mongo.Connect(ctx, clientOptions)
	if err != nil {
		log.Fatalf("Failed to connect to MongoDB: %v", err)
	}

	err = client.Ping(ctx, nil)
	if err != nil {
		log.Fatalf("Failed to ping MongoDB: %v", err)
	}

	mongoClient = client
	db = client.Database("credits_db")
	log.Println("MongoDB initialized.")
}

func UpdateUserBalance(ctx context.Context, userID string, amount int) error {
	collection := db.Collection("users")

	// Upsert to increment balance, ensuring the user doc exists
	filter := bson.M{"user_id": userID}
	update := bson.M{
		"$inc": bson.M{"balance": amount},
	}
	opts := options.Update().SetUpsert(true)

	_, err := collection.UpdateOne(ctx, filter, update, opts)
	return err
}

func DeductCreditsDB(ctx context.Context, userID string, amount int) (bool, error) {
	collection := db.Collection("users")
	filter := bson.M{
		"user_id": userID,
		"balance": bson.M{"$gte": amount},
	}
	update := bson.M{
		"$inc": bson.M{"balance": -amount},
	}
	res, err := collection.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, err
	}
	return res.ModifiedCount > 0, nil
}

type UserBatch struct {
	Amount       int
	HighestMsgID string
}



func BulkUpdateUserBalances(ctx context.Context, userBatches map[string]*UserBatch) error {
	collection := db.Collection("users")
	var models []mongo.WriteModel

	for userID, batch := range userBatches {
		if batch.Amount == 0 {
			continue
		}
		
		// Optimistic Locking: Only update if the DB's last_synced_id is OLDER than the new HighestMsgID
		// Or if last_synced_id doesn't exist yet
		filter := bson.M{
			"user_id": userID,
			"$or": []bson.M{
				{"last_synced_id": bson.M{"$lt": batch.HighestMsgID}},
				{"last_synced_id": bson.M{"$exists": false}},
			},
		}
		
		// Use aggregation pipeline to clamp balance at 0
		update := []bson.M{
			{
				"$set": bson.M{
					"balance": bson.M{
						"$max": bson.A{
							0,
							bson.M{"$add": bson.A{bson.M{"$ifNull": bson.A{"$balance", 0}}, batch.Amount}},
						},
					},
					"last_synced_id": batch.HighestMsgID,
				},
			},
		}
		
		model := mongo.NewUpdateOneModel().SetFilter(filter).SetUpdate(update).SetUpsert(true)
		models = append(models, model)
	}

	if len(models) == 0 {
		return nil
	}

	opts := options.BulkWrite().SetOrdered(false)
	_, err := collection.BulkWrite(ctx, models, opts)
	if err != nil {
		return err
	}
	
	return nil
}





func GetAndClearDirtyUsers(ctx context.Context) ([]string, error) {
	collection := db.Collection("dirty_users")
	cursor, err := collection.Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	var results []bson.M
	if err = cursor.All(ctx, &results); err != nil {
		return nil, err
	}
	
	var userIDs []string
	for _, res := range results {
		if id, ok := res["user_id"].(string); ok {
			userIDs = append(userIDs, id)
		}
	}
	
	if len(userIDs) > 0 {
		collection.DeleteMany(ctx, bson.M{"user_id": bson.M{"$in": userIDs}})
	}
	return userIDs, nil
}

func MarkUserDirty(ctx context.Context, userID string) {
	collection := db.Collection("dirty_users")
	filter := bson.M{"user_id": userID}
	update := bson.M{"$set": bson.M{"user_id": userID}}
	opts := options.Update().SetUpsert(true)
	collection.UpdateOne(ctx, filter, update, opts)
}

func GetUserBalanceDB(ctx context.Context, userID string) (int, error) {
	collection := db.Collection("users")
	var result struct {
		Balance int `bson:"balance"`
	}
	err := collection.FindOne(ctx, bson.M{"user_id": userID}).Decode(&result)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return 0, nil
		}
		return 0, err
	}
	return result.Balance, nil
}

type TransactionLog struct {
	StreamID  string    `bson:"stream_id"`
	UserID    string    `bson:"user_id"`
	Amount    int       `bson:"amount"`
	Type      string    `bson:"type"`
	TxID      string    `bson:"tx_id"`
	CreatedAt time.Time `bson:"created_at"`
}

func LogTransactions(ctx context.Context, logs []TransactionLog) error {
	if len(logs) == 0 {
		return nil
	}
	collection := db.Collection("transaction_logs")
	var docs []interface{}
	for _, logEntry := range logs {
		docs = append(docs, logEntry)
	}
	
	// Set ordered to false so that if a batch retry causes a unique key constraint error (if we add one later),
	// the rest of the batch still goes through.
	opts := options.InsertMany().SetOrdered(false)
	_, err := collection.InsertMany(ctx, docs, opts)
	return err
}
