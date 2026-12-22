package passwordpolicy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/fluencelabs/rauthy-go"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
	kube "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
	"github.com/fluencelabs/crossplane-provider-rauthy/internal/controller/rauthyconn"
)

var (
	errPolicies = errors.New(
		"are not supported: use [*], or Observe and Update with any of Create, LateInitialize and Delete " +
			"(Delete only with Create), or [] to pause; the policy cannot be read back from Rauthy, only written",
	)
	errConnectionSecret = errors.New(
		"writeConnectionSecretToRef is not supported: a PasswordPolicy has no connection details; remove it",
	)
	errCreate = errors.New("a PasswordPolicy never creates: Rauthy always holds exactly one password policy")
	// errNoEcho is returned when Rauthy accepts a write without returning the
	// policy it applied.
	errNoEcho = errors.New(
		"the write was accepted, but Rauthy did not return the password policy it applied; retrying",
	)
)

// api is the part of the Rauthy client the controller uses. There is no read:
// Rauthy refuses GET /password_policy to an API key.
type api interface {
	UpdatePasswordPolicy(ctx context.Context, req rauthy.PasswordPolicy) (*rauthy.PasswordPolicy, error)
}

// external writes one PasswordPolicy to Rauthy. The policy cannot be read, so
// status.atProvider, the record of the last write, stands in for it: the
// resource is up to date while that write is of the current spec, at the
// current generation, to the current backend, younger than resync and not
// superseded by another PasswordPolicy's later write.
type external struct {
	api     api
	backend string
	// reader reads PasswordPolicies and ClusterProviderConfigs from the API
	// server, bypassing the cache, for the singleton guard.
	reader kube.Reader
	// namespace is the only one whose PasswordPolicies may write.
	namespace string
	resync    time.Duration
	clock     clock.PassiveClock
	// log is the provider's own log, never shown on the resource.
	log logging.Logger
}

// Observe reports the policy as existing until the resource is deleted: a
// Rauthy instance always has one, so Create is never called and deletion
// needs no call to Rauthy.
func (e *external) Observe(ctx context.Context, cr *v1alpha1.PasswordPolicy) (managed.ExternalObservation, error) {
	if meta.WasDeleted(cr) {
		return managed.ExternalObservation{}, nil
	}
	if err := checkSpec(cr); err != nil {
		cr.SetConditions(xpv2.Unavailable())
		return managed.ExternalObservation{}, err
	}
	want := request(&cr.Spec.ForProvider)
	at := cr.Status.AtProvider
	// A spec edit, such as spec.providerConfigRef moved away and back, bumps
	// the generation, so the record of a write made before it is not trusted:
	// another PasswordPolicy may have written the instance meanwhile and left
	// no record of it since. Editing a ClusterProviderConfig's url away and
	// back bumps nothing: superseded sees such a write only while the other
	// record is still there, and once it is gone the window ends at the next
	// resync.
	upToDate := at.AppliedHash == appliedHash(e.backend, want) && e.fresh(at.AppliedAt) &&
		at.AppliedGeneration == cr.GetGeneration()
	if upToDate {
		superseded, err := e.superseded(ctx, cr)
		if err != nil {
			cr.SetConditions(xpv2.Unavailable())
			return managed.ExternalObservation{}, err
		}
		upToDate = !superseded
	}
	if upToDate {
		cr.SetConditions(echoCondition(want, fromValues(at.Policy)))
	} else {
		// Unconfirmed until the write this reconcile makes next.
		cr.SetConditions(xpv2.Unavailable())
	}
	return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: upToDate}, nil
}

// fresh tells whether a write made at t is younger than the resync interval.
func (e *external) fresh(t *metav1.Time) bool {
	if t == nil {
		return false
	}
	age := e.clock.Since(t.Time)
	return age >= 0 && age < e.resync
}

func (e *external) Create(context.Context, *v1alpha1.PasswordPolicy) (managed.ExternalCreation, error) {
	return managed.ExternalCreation{}, errCreate
}

// Update replaces the policy in Rauthy with the whole spec and records the
// write.
func (e *external) Update(ctx context.Context, cr *v1alpha1.PasswordPolicy) (managed.ExternalUpdate, error) {
	if cr.Status.Backend != e.backend {
		// cr moved to another instance: whatever it wrote to the one it
		// recorded no longer holds there, so the record is dropped before
		// anything else can fail, and status is persisted even then.
		cr.Status.Backend = ""
		cr.Status.AtProvider = v1alpha1.PasswordPolicyObservation{}
	}
	if err := e.checkSingleton(ctx, cr); err != nil {
		// Observe asked for this write because the record no longer tells
		// what the instance holds, perhaps because another resource wrote it
		// since. Once that resource is gone nothing else would tell, so the
		// hash is forgotten and the write is made when the guard allows it.
		// The instance and the time of the write stay, so the guard still
		// orders cr among the others.
		cr.Status.AtProvider.AppliedHash = ""
		return managed.ExternalUpdate{}, err
	}
	want := request(&cr.Spec.ForProvider)
	got, err := e.api.UpdatePasswordPolicy(ctx, want)
	now := metav1.NewTime(e.clock.Now())
	// The client makes one attempt. A 4xx almost always means Rauthy refused
	// the write before storing it, so the earlier record of this same
	// instance stands; a record of another instance was dropped above,
	// whatever the answer. Rarely Rauthy answers 400 after storing the policy,
	// when its cache fails to take it; that cannot be told apart from its own
	// payload check, which is also a 400, and the record then stands until the
	// next write. Any other failure may have been applied: Rauthy may store the
	// policy and then fail, the client may time out after sending it, or the
	// answer may not decode. Such a write is recorded as unconfirmed, like one
	// Rauthy does not echo below: the cost is one more write from each
	// PasswordPolicy that stops trusting its record. A 3xx, which the client
	// does not follow, was not applied, but is recorded as unconfirmed too, so
	// that one rule covers every failure but a 4xx. The transport's error
	// names the instance's address, so only the log gets it.
	if err != nil {
		e.log.Info("Cannot write the Rauthy password policy",
			"resource", kube.ObjectKeyFromObject(cr).String(), "error", err.Error())
		err = fmt.Errorf("cannot write the Rauthy password policy: %w", rauthyconn.ShownError(err))
		if !rauthyconn.IsClientError(err) {
			e.recordUnconfirmed(cr, now)
		}
		return managed.ExternalUpdate{}, err
	}
	// The client decodes an empty body into the zero policy, which no valid
	// spec asks for: Rauthy applied the write without saying what it applied.
	if got == nil || *got == (rauthy.PasswordPolicy{}) {
		e.recordUnconfirmed(cr, now)
		return managed.ExternalUpdate{}, errNoEcho
	}
	cr.Status.Backend = e.backend
	cr.Status.AtProvider = v1alpha1.PasswordPolicyObservation{
		AppliedHash:       appliedHash(e.backend, want),
		AppliedAt:         &now,
		AppliedGeneration: cr.GetGeneration(),
		Policy:            values(got),
	}
	cr.SetConditions(echoCondition(want, *got))
	return managed.ExternalUpdate{}, nil
}

// recordUnconfirmed records a write to this instance at now that Rauthy did
// not confirm: without a hash, so it is retried, and another PasswordPolicy's
// record of this instance is no longer trusted.
func (e *external) recordUnconfirmed(cr *v1alpha1.PasswordPolicy, now metav1.Time) {
	cr.Status.Backend = e.backend
	cr.Status.AtProvider = v1alpha1.PasswordPolicyObservation{AppliedAt: &now}
}

// Delete leaves the policy in Rauthy as it is. Observe reports a deleted
// resource as gone, so the reconciler does not even call it.
func (e *external) Delete(context.Context, *v1alpha1.PasswordPolicy) (managed.ExternalDelete, error) {
	return managed.ExternalDelete{}, nil
}

func (e *external) Disconnect(context.Context) error { return nil }

// echoCondition is Available when Rauthy applied the policy that was sent,
// and otherwise names the fields it applied differently.
func echoCondition(want, got rauthy.PasswordPolicy) xpv2.Condition {
	diff := differences(want, got)
	if len(diff) == 0 {
		return xpv2.Available()
	}
	return xpv2.Unavailable().WithMessage(fmt.Sprintf(
		"Rauthy applied a policy that differs from the spec in %s; see status.atProvider.policy",
		strings.Join(diff, ", ")))
}

// checkSpec refuses what this resource cannot honour. It admits the same
// management policies as the CRD: every policy is * (none pauses), or there
// is no *, Observe and Update are both present, and Delete comes only with
// Create. Those are the sets crossplane-runtime supports that write.
func checkSpec(cr *v1alpha1.PasswordPolicy) error {
	if cr.GetWriteConnectionSecretToReference() != nil {
		return errConnectionSecret
	}
	p := cr.GetManagementPolicies()
	if !supportedPolicies(p) {
		return fmt.Errorf("management policies %v %w", p, errPolicies)
	}
	return nil
}

func supportedPolicies(p xpv2.ManagementPolicies) bool {
	all := true
	for _, a := range p {
		all = all && a == xpv2.ManagementActionAll
	}
	if all {
		return true
	}
	return !slices.Contains(p, xpv2.ManagementActionAll) &&
		slices.Contains(p, xpv2.ManagementActionObserve) &&
		slices.Contains(p, xpv2.ManagementActionUpdate) &&
		(!slices.Contains(p, xpv2.ManagementActionDelete) || slices.Contains(p, xpv2.ManagementActionCreate))
}
