package rauthyconn_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/fluencelabs/rauthy-go"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// TestClientMakesOneAttempt: the client Connect builds sends a write once,
// even on a status rauthy-go would otherwise retry. Controllers rely on this
// to confirm ownership again before every write.
func TestClientMakesOneAttempt(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()
			var puts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut && r.URL.Path == rauthy.APIBasePath+"/password_policy" {
					puts.Add(1)
				}
				w.WriteHeader(status)
			}))
			t.Cleanup(srv.Close)
			c, err := rauthyconn.NewClient(srv.URL, "test$key")
			if err != nil {
				t.Fatal(err)
			}

			_, err = c.UpdatePasswordPolicy(context.Background(), rauthy.PasswordPolicy{LengthMin: 8, LengthMax: 128})
			var apiErr *rauthy.APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != status {
				t.Errorf("UpdatePasswordPolicy error = %v, want APIError with status %d", err, status)
			}
			if got := puts.Load(); got != 1 {
				t.Errorf("PUT attempts = %d, want 1", got)
			}
		})
	}
}
