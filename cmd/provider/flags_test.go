package main

import (
	"testing"
	"time"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestParseFlags: the PasswordPolicy flags reach the controller's options,
// and a resync that is not positive is refused.
func TestParseFlags(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		args []string
		want passwordpolicy.Options
		bad  bool
	}{
		"defaults": {want: passwordpolicy.Options{Resync: passwordpolicy.DefaultResync}},
		"resync 5m": {
			args: []string{"--password-policy-resync=5m"},
			want: passwordpolicy.Options{Resync: 5 * time.Minute},
		},
		"resync 0":              {args: []string{"--password-policy-resync=0s"}, bad: true},
		"resync negative":       {args: []string{"--password-policy-resync=-1m"}, bad: true},
		"resync not a duration": {args: []string{"--password-policy-resync=soon"}, bad: true},
		"namespace": {
			args: []string{"--password-policy-namespace=rauthy"},
			want: passwordpolicy.Options{Resync: passwordpolicy.DefaultResync, Namespace: "rauthy"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, err := parseFlags(tc.args)
			if tc.bad {
				if err == nil {
					t.Fatalf("parseFlags(%q) = %+v, want an error", tc.args, f)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFlags(%q): %v", tc.args, err)
			}
			if got := f.passwordPolicyOptions(); got != tc.want {
				t.Errorf("options = %+v, want %+v", got, tc.want)
			}
		})
	}
}
