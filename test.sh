#!/bin/bash

# Ensure services are up
echo "Make sure you have run: docker-compose up -d --build"
echo "Waiting a few seconds for services to be ready..."
sleep 5

USER_ID="user-123"

# 1. Initialize Balance
echo -e "\n=== 1. Initializing Balance to 100 ==="
curl -s -X POST http://localhost:8080/add \
  -H "Content-Type: application/json" \
  -d "{\"user_id\": \"$USER_ID\", \"amount\": 100}"
echo -e "\n"

# 2. Check current balance
echo -e "=== 2. Checking Fast Balance (Redis) ==="
curl -s -X GET http://localhost:8080/balance/$USER_ID
echo -e "\n"

# 3. Deduct credits with idempotency key
echo -e "=== 3. Deducting 25 Credits ==="
curl -s -X POST http://localhost:8080/deduct \
  -H "Content-Type: application/json" \
  -d "{\"user_id\": \"$USER_ID\", \"amount\": 25, \"idempotency_key\": \"tx-abc-123\"}"
echo -e "\n"

# 4. Try duplicate transaction
echo -e "=== 4. Deducting again with same idempotency key (Should Fail) ==="
curl -s -X POST http://localhost:8080/deduct \
  -H "Content-Type: application/json" \
  -d "{\"user_id\": \"$USER_ID\", \"amount\": 25, \"idempotency_key\": \"tx-abc-123\"}"
echo -e "\n"

# 5. Check fast balance again (Should be 75)
echo -e "=== 5. Checking Fast Balance (Redis) - Should be 75 ==="
curl -s -X GET http://localhost:8080/balance/$USER_ID
echo -e "\n"

# 6. Wait for Write-Behind
echo -e "Waiting 3 seconds for background worker to sync to MongoDB..."
sleep 3

# 7. Check Mongo
echo -e "=== 6. Checking Database Balance directly (MongoDB) ==="
docker exec -it credits-mongo-1 mongosh credits_db --eval "db.users.findOne({user_id: '$USER_ID'})"
echo -e "\n"

echo "Done!"
