package main

import (
	"strings"
	"testing"
	"time"

	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/passwordpolicy"
)

// TestParseFlags: the PasswordPolicy flags reach the controller's options,
// and a resync that is not positive is refused, as is a namespace that is not
// a namespace name or one given without leader election; an empty namespace
// is accepted, with or without leader election.
func TestParseFlags(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		args []string
		want passwordpolicy.Options
		bad  bool
		// names is what the error of a bad case must name, when set.
		names string
	}{
		// The documented default, not the constant, so changing one alone fails.
		"defaults": {want: passwordpolicy.Options{Resync: time.Hour}},
		"resync 5m": {
			args: []string{"--password-policy-resync=5m"},
			want: passwordpolicy.Options{Resync: 5 * time.Minute},
		},
		"resync 0": {
			args: []string{"--password-policy-resync=0s"}, bad: true, names: "--password-policy-resync",
		},
		"resync negative": {
			args: []string{"--password-policy-resync=-1m"}, bad: true, names: "--password-policy-resync",
		},
		// kingpin's parse error names no flag, only the value it could not read.
		"resync not a duration": {args: []string{"--password-policy-resync=soon"}, bad: true, names: `"soon"`},
		"namespace": {
			args: []string{"--password-policy-namespace=rauthy", "--leader-election"},
			want: passwordpolicy.Options{Resync: passwordpolicy.DefaultResync, Namespace: "rauthy"},
		},
		"namespace without leader election": {
			args:  []string{"--password-policy-namespace=rauthy"},
			bad:   true,
			names: "--leader-election",
		},
		"leader election alone": {
			args: []string{"--leader-election"},
			want: passwordpolicy.Options{Resync: passwordpolicy.DefaultResync},
		},
		"namespace empty": {
			args: []string{"--password-policy-namespace="},
			want: passwordpolicy.Options{Resync: passwordpolicy.DefaultResync},
		},
		"namespace with uppercase": {
			args:  []string{"--password-policy-namespace=Rauthy-System", "--leader-election"},
			bad:   true,
			names: "--password-policy-namespace",
		},
		"namespace with a slash": {
			args:  []string{"--password-policy-namespace=rauthy/system", "--leader-election"},
			bad:   true,
			names: "--password-policy-namespace",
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
				if !strings.Contains(err.Error(), tc.names) {
					t.Errorf("parseFlags(%q) = %q, want it to name %s", tc.args, err, tc.names)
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

// TestParseFlagsLeaderElectionFromEnv: LEADER_ELECTION=true, which the
// provider also reads, enables leader election for PasswordPolicy too. Not
// parallel: it sets the environment.
//
//nolint:paralleltest // t.Setenv cannot be used in a parallel test.
func TestParseFlagsLeaderElectionFromEnv(t *testing.T) {
	t.Setenv("LEADER_ELECTION", "true")
	f, err := parseFlags([]string{"--password-policy-namespace=rauthy"})
	if err != nil {
		t.Fatalf("parseFlags with LEADER_ELECTION=true: %v", err)
	}
	if !f.leaderElection || f.passwordPolicyNamespace != "rauthy" {
		t.Errorf("leader election %t, namespace %q; want true and rauthy", f.leaderElection, f.passwordPolicyNamespace)
	}
}
