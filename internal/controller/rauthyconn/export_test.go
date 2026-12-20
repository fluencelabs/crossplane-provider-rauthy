package rauthyconn

import "github.com/fluencelabs/rauthy-go"

// NewClient is newClient, the client every controller gets from Connect.
func NewClient(baseURL, key string) (*rauthy.Client, error) {
	return newClient(baseURL, key)
}
