package passwordpolicy_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/fluencelabs/rauthy-go"
)

const (
	policyPath = "/auth/v1/password_policy"
	testKey    = "crossplane$abc123"
	// redirectPath is where a 3xx failPut points its Location.
	redirectPath = "/redirect-target"
)

// policyFields are the keys of the PUT body. Every write must carry all of
// them, null for no requirement: Rauthy replaces the whole policy.
func policyFields() []string {
	return []string{
		"length_min", "length_max", "include_lower_case", "include_upper_case",
		"include_digits", "include_special", "valid_days", "not_recently_used",
	}
}

// fakeRauthy serves the password policy endpoint as Rauthy 0.37.2 does to an
// API key: PUT replaces the policy and returns it, GET is refused with 401.
// It serves the endpoint under any path prefix, so two configs can point at
// two instances of one server.
type fakeRauthy struct {
	srv *httptest.Server

	mu sync.Mutex
	// calls are the requests for the policy, by method and path. Requests
	// for other paths are answered 404 and not recorded: in envtest another
	// package's controller may still reach a port this server reuses.
	calls  []string
	bodies []map[string]json.RawMessage
	policy *rauthy.PasswordPolicy
	// echo, when set, turns the stored policy into the one the PUT returns.
	echo func(rauthy.PasswordPolicy) rauthy.PasswordPolicy
	// failPut, when set, is the status every PUT is answered with instead.
	// A 3xx carries a Location pointing at redirectPath on this server.
	failPut int
	// failBody, when set, is the JSON body a failPut answer carries; the
	// answer has no body otherwise.
	failBody string
	// redirected counts the requests that reached redirectPath.
	redirected int
	// emptyPut, when set, is the 2xx status every PUT is answered with, with
	// no body, after the policy is stored.
	emptyPut int
	// garbledPut, when set, answers every PUT 200 with a body that is not
	// JSON, after the policy is stored.
	garbledPut bool
	// hangPut, when set, leaves every PUT unanswered after the policy is
	// stored, until the client gives up.
	hangPut bool
}

// newFakeRauthy starts the fake. The test fails if any GET reaches it.
func newFakeRauthy(t *testing.T) *fakeRauthy {
	t.Helper()
	f := &fakeRauthy{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(func() {
		f.srv.Close()
		if n := f.count(http.MethodGet); n != 0 {
			t.Errorf("%d GET requests reached Rauthy, want none: it refuses them to an API key: %v", n, f.calls)
		}
	})
	return f
}

func (f *fakeRauthy) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == redirectPath {
		f.mu.Lock()
		f.redirected++
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if !strings.HasSuffix(r.URL.Path, policyPath) {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	hang := false
	switch {
	case r.Header.Get("Authorization") != "API-Key "+testKey, r.Method == http.MethodGet:
		w.WriteHeader(http.StatusUnauthorized)
	case r.Method == http.MethodPut && f.failPut != 0:
		if f.failPut >= 300 && f.failPut < 400 {
			w.Header().Set("Location", redirectPath)
		}
		if f.failBody != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(f.failPut)
		_, _ = io.WriteString(w, f.failBody)
	case r.Method == http.MethodPut:
		hang = f.put(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
	f.mu.Unlock()
	if hang {
		<-r.Context().Done()
	}
}

// put stores the policy and answers, unless the PUT is to hang, which it
// reports.
func (f *fakeRauthy) put(w http.ResponseWriter, r *http.Request) bool {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	var fields map[string]json.RawMessage
	var p rauthy.PasswordPolicy
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &p) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	f.bodies = append(f.bodies, fields)
	if f.echo != nil {
		p = f.echo(p)
	}
	f.policy = &p
	switch {
	case f.hangPut:
		return true
	case f.emptyPut != 0:
		w.WriteHeader(f.emptyPut)
	case f.garbledPut:
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "<html>Bad Gateway</html>")
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p)
	}
	return false
}

func (f *fakeRauthy) redirects() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.redirected
}

func (f *fakeRauthy) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, method+" ") {
			n++
		}
	}
	return n
}

// countCall counts the requests for the policy that were call, a method and
// a path.
func (f *fakeRauthy) countCall(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

// lastBody is the body of the last PUT, by key.
func (f *fakeRauthy) lastBody() map[string]json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) == 0 {
		return nil
	}
	return f.bodies[len(f.bodies)-1]
}

func (f *fakeRauthy) stored() *rauthy.PasswordPolicy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.policy
}
