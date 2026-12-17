package passwordpolicy

import (
	"context"
	"errors"
	"fmt"

	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/fluencelabs/rauthy-go"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// ErrSingleton is returned when another PasswordPolicy manages the password
// policy of the same Rauthy instance.
var ErrSingleton = errors.New("a Rauthy instance has one password policy, so only one PasswordPolicy may manage it")

// checkSingleton refuses to write when another PasswordPolicy that is not
// being deleted claims this Rauthy instance. Another resource claims it when
// its status records the instance, or when it records none yet, would write
// to this instance by its config, and is older than cr. The second rule
// gives two new resources the same answer, whichever is reconciled first; it
// does not apply once cr records the instance itself.
func (e *external) checkSingleton(ctx context.Context, cr *v1alpha1.PasswordPolicy) error {
	l := &v1alpha1.PasswordPolicyList{}
	if err := e.reader.List(ctx, l); err != nil {
		return fmt.Errorf("cannot list PasswordPolicies: %w", err)
	}
	for i := range l.Items {
		other := &l.Items[i]
		if other.UID == cr.UID || meta.WasDeleted(other) {
			continue
		}
		claims, err := e.claims(ctx, cr, other)
		if err != nil {
			return err
		}
		if claims {
			return fmt.Errorf("PasswordPolicy %q already manages the password policy of this Rauthy instance; "+
				"delete one of the two: %w", other.Name, ErrSingleton)
		}
	}
	return nil
}

func (e *external) claims(ctx context.Context, cr, other *v1alpha1.PasswordPolicy) (bool, error) {
	if other.Status.Backend != "" {
		return other.Status.Backend == e.backend, nil
	}
	if cr.Status.Backend == e.backend || !precedes(other, cr) {
		return false, nil
	}
	ref := other.GetProviderConfigReference()
	if ref == nil || ref.Kind != v1alpha1.ClusterProviderConfigKind {
		return false, nil
	}
	if ref.Name == e.config {
		return true, nil
	}
	pc := &v1alpha1.ClusterProviderConfig{}
	if err := e.reader.Get(ctx, types.NamespacedName{Name: ref.Name}, pc); err != nil {
		if kerrors.IsNotFound(err) {
			return false, nil // It cannot write either.
		}
		return false, fmt.Errorf("cannot get ClusterProviderConfig %q of PasswordPolicy %q: %w",
			ref.Name, other.Name, err)
	}
	return backendOf(pc.Spec.URL) == e.backend, nil
}

// backendOf is the BackendIdentity of the Rauthy instance at url, as
// rauthyconn.Connect derives it, or "" for a url it would refuse. The key
// only satisfies the client constructor; nothing is sent.
func backendOf(url string) string {
	c, err := rauthy.New(url, "unused")
	if err != nil {
		return ""
	}
	b, err := rauthyconn.BackendIdentity(c.BaseURL().Reveal())
	if err != nil {
		return ""
	}
	return b
}

// precedes orders resources by age, then by name.
func precedes(a, b *v1alpha1.PasswordPolicy) bool {
	ta, tb := a.GetCreationTimestamp(), b.GetCreationTimestamp()
	if !ta.Equal(&tb) {
		return ta.Before(&tb)
	}
	return a.Name < b.Name
}
