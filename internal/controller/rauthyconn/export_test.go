package rauthyconn

import "github.com/fluencelabs/rauthy-go"

// ErrNoAPIKey is errNoAPIKey, the error of a missing or blank API key.
var ErrNoAPIKey = errNoAPIKey

// NewClient is newClient, the client every controller gets from Connect.
func NewClient(baseURL, key string) (*rauthy.Client, error) {
	return newClient(baseURL, key)
}
