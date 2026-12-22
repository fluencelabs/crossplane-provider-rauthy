package passwordpolicy

import (
	"context"
	"errors"
	"fmt"

	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

// ErrSingleton is returned when another PasswordPolicy manages the password
// policy of the same Rauthy instance.
var ErrSingleton = errors.New("a Rauthy instance has one password policy, so only one PasswordPolicy may manage it")

// ErrSingletonUnknown is returned when the guard cannot tell whether another
// PasswordPolicy manages the password policy of the same Rauthy instance.
var ErrSingletonUnknown = errors.New("cannot tell whether another PasswordPolicy manages this Rauthy instance")

var errNoNamespace = errors.New(
	"cannot check for another PasswordPolicy: the provider allows no namespace to hold one",
)

// checkSingleton refuses to write when another PasswordPolicy in the allowed
// namespace, not being deleted, claims this Rauthy instance. Another resource
// claims it when its status records the instance, its config still points at
// the instance, and either cr records it not or the other one is older. So
// the first resource to write keeps the instance, and of two that both wrote
// the older one does. A resource records the instance once a write may have
// reached it, not when Rauthy refused the write with a 4xx, and a resource
// that records no instance claims nothing. The refusal does not name the
// other resource; the provider's log does. Without an allowed namespace it
// refuses rather than look in every namespace.
func (e *external) checkSingleton(ctx context.Context, cr *v1alpha1.PasswordPolicy) error {
	others, err := e.peers(ctx, cr)
	if err != nil {
		return err
	}
	for _, other := range others {
		if meta.WasDeleted(other) {
			continue
		}
		if cr.Status.Backend == e.backend && !precedes(other, cr) {
			continue
		}
		points, readErr := e.pointsHere(ctx, other)
		if readErr != nil {
			return e.refuse(cr, other,
				"Refusing to write: cannot check another PasswordPolicy that records this Rauthy instance",
				fmt.Errorf("%w: reading its ClusterProviderConfig failed with reason %s; retrying",
					ErrSingletonUnknown, reasonOf(readErr)),
				"error", readErr.Error())
		}
		if points {
			return e.refuse(cr, other, "Refusing to write: another PasswordPolicy manages this Rauthy instance",
				fmt.Errorf("another PasswordPolicy already manages the password policy of this Rauthy instance "+
					"(the provider log names it); delete one of the two: %w", ErrSingleton))
		}
	}
	return nil
}

// superseded tells whether another PasswordPolicy in the allowed namespace
// recorded a write to this Rauthy instance no earlier than cr's, so that
// cr's record no longer tells what the instance holds. That happens when the
// guard let the other one write while cr's config was missing or unusable
// (no reference, wrong kind, not found, unusable URL), or over cr as the
// older of the two, a write Rauthy did not confirm included. The
// other one need not still point here or exist beyond its deletion
// timestamp: its write stands until overwritten. A record that is gone, of a
// resource deleted or written elsewhere since, is not seen here; cr, which
// the guard refused while that record stood, forgot its hash in Update then,
// so it writes again once the refusal lifts. Moving cr's
// own spec.providerConfigRef away and back bumps cr's generation, which
// Observe checks instead; editing a ClusterProviderConfig's url away and back
// bumps nothing, and then only this check guards cr's record.
// Records are kept to the second, so a write in the same second counts as
// later, and the guard then decides who writes again. This ordering assumes
// the clocks of the provider replicas agree; a later write made within their
// skew can go unseen until the next resync rewrites it.
func (e *external) superseded(ctx context.Context, cr *v1alpha1.PasswordPolicy) (bool, error) {
	others, err := e.peers(ctx, cr)
	if err != nil {
		return false, err
	}
	mine := cr.Status.AtProvider.AppliedAt
	for _, other := range others {
		at := other.Status.AtProvider.AppliedAt
		if at == nil {
			continue
		}
		if !at.Before(mine) {
			e.log.Info("Not trusting the recorded write: another PasswordPolicy wrote this Rauthy instance since",
				"resource", kube.ObjectKeyFromObject(cr).String(),
				"written-by", kube.ObjectKeyFromObject(other).String())
			return true, nil
		}
	}
	return false, nil
}

// peers lists, uncached, the other PasswordPolicies in the allowed namespace
// whose status records this Rauthy instance, those being deleted included.
// Connect refuses every other namespace, so nothing there can write. Without
// an allowed namespace it returns errNoNamespace rather than look in every
// namespace.
func (e *external) peers(ctx context.Context, cr *v1alpha1.PasswordPolicy) ([]*v1alpha1.PasswordPolicy, error) {
	if e.namespace == "" {
		return nil, errNoNamespace
	}
	l := &v1alpha1.PasswordPolicyList{}
	if err := e.reader.List(ctx, l, kube.InNamespace(e.namespace)); err != nil {
		return nil, fmt.Errorf("cannot list PasswordPolicies: %w", err)
	}
	var others []*v1alpha1.PasswordPolicy
	for i := range l.Items {
		other := &l.Items[i]
		if other.UID == cr.UID || other.Status.Backend != e.backend {
			continue
		}
		others = append(others, other)
	}
	return others, nil
}

// refuse logs msg with both resources, so only the provider's operator learns
// which one blocks cr, and returns err, which names neither.
func (e *external) refuse(cr, other *v1alpha1.PasswordPolicy, msg string, err error, kv ...any) error {
	e.log.Info(msg, append([]any{
		"refused", kube.ObjectKeyFromObject(cr).String(),
		"recorded-by", kube.ObjectKeyFromObject(other).String(),
	}, kv...)...)
	return err
}

// reasonOf is the API server's reason for err or, when it gave none, a class
// of failure that names no object: Timeout, Canceled or Unknown. A Status
// with an empty reason gave none: StatusReasonUnknown is the empty reason.
// Timeout covers both the provider's own deadline and the API server's
// Timeout reason; the provider's log tells them apart. err itself names the
// config, so it is not shown.
func reasonOf(err error) string {
	if r := kerrors.ReasonForError(err); r != metav1.StatusReasonUnknown {
		return string(r)
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "Timeout"
	case errors.Is(err, context.Canceled):
		return "Canceled"
	}
	return "Unknown"
}

// pointsHere tells whether other's ClusterProviderConfig, read now, still
// names this Rauthy instance: a resource moved to another instance no longer
// manages the one it recorded. A reference or config other cannot write
// through points nowhere: no providerConfigRef, a kind other than
// ClusterProviderConfig, a config that does not exist and a url no client can
// be built for, each of which Connect refuses too. Only the reference and the
// url are checked, not other's credentials or whether it is paused, so a
// resource that cannot write today but records this instance still blocks;
// any other failure to read its config is returned, and the guard refuses.
func (e *external) pointsHere(ctx context.Context, other *v1alpha1.PasswordPolicy) (bool, error) {
	b, err := rauthyconn.BackendFor(ctx, e.reader, other)
	switch {
	case errors.Is(err, rauthyconn.ErrNoProviderConfig), errors.Is(err, rauthyconn.ErrUnsupportedKind),
		errors.Is(err, rauthyconn.ErrUnusableURL), kerrors.IsNotFound(err):
		return false, nil
	case err != nil:
		return false, err
	}
	return b == e.backend, nil
}

// precedes orders resources by age, then by namespace and name, which
// together are unique, so of two resources exactly one precedes the other.
func precedes(a, b *v1alpha1.PasswordPolicy) bool {
	ta, tb := a.GetCreationTimestamp(), b.GetCreationTimestamp()
	if !ta.Equal(&tb) {
		return ta.Before(&tb)
	}
	if a.Namespace != b.Namespace {
		return a.Namespace < b.Namespace
	}
	return a.Name < b.Name
}
