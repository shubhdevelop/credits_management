// Package cache provides basic constants and mathematical functions.
package cache

import (
	"context"
	"fmt"

	glide "github.com/valkey-io/valkey-glide/go/v2"
	"github.com/valkey-io/valkey-glide/go/v2/config"
)

func ValkeyInit(host string, port int) (*glide.Client, error) {
	config := config.NewClientConfiguration().WithAddress(&config.NodeAddress{Host: host, Port: port})

	client, err := glide.NewClient(config)
	if err != nil {
		fmt.Println("There was an error: ", err)
		return nil, err
	}

	res, err := client.Ping(context.Background())
	if err != nil {
		fmt.Println("There was an error: ", err)
	}
	// Valkey responds with PONG
	fmt.Printf("Connected! Server responded: %s\n", res)
	client.Close()
	return client, nil
}

// Todo: Write function to invoke the valkey function for add, deduct, get balance
