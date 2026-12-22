package v1alpha1

import (
	xpv2 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The bounds below transcribe the ones Rauthy enforces on its password
// policy.

// PasswordPolicyParameters are the rules Rauthy applies to every password a
// user sets.
//
// The provider sends the whole policy on every write and Rauthy replaces the
// policy it holds with it, so an omitted optional field is not "keep the
// current value" but "no such requirement".
//
// Rauthy does not check the fields against each other. A policy whose minimum
// length exceeds its maximum, or whose required characters do not fit into
// the maximum length, is accepted and then makes every later attempt to set a
// password fail, so both are refused here.
// +kubebuilder:validation:XValidation:rule="self.lengthMin <= self.lengthMax",message="lengthMin must not exceed lengthMax"
// +kubebuilder:validation:XValidation:rule="(has(self.includeLowerCase) ? self.includeLowerCase : 0) + (has(self.includeUpperCase) ? self.includeUpperCase : 0) + (has(self.includeDigits) ? self.includeDigits : 0) + (has(self.includeSpecial) ? self.includeSpecial : 0) <= self.lengthMax",message="the required lower case, upper case, digit and special characters together must not exceed lengthMax"
type PasswordPolicyParameters struct {
	// LengthMin is the minimum length of a password.
	// +kubebuilder:validation:Minimum=8
	// +kubebuilder:validation:Maximum=128
	LengthMin int32 `json:"lengthMin"`

	// LengthMax is the maximum length of a password.
	// +kubebuilder:validation:Minimum=8
	// +kubebuilder:validation:Maximum=128
	LengthMax int32 `json:"lengthMax"`

	// IncludeLowerCase is the minimum number of lower case letters in a
	// password. Omitted means no requirement.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=32
	IncludeLowerCase *int32 `json:"includeLowerCase,omitempty"`

	// IncludeUpperCase is the minimum number of upper case letters in a
	// password. Omitted means no requirement.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=32
	IncludeUpperCase *int32 `json:"includeUpperCase,omitempty"`

	// IncludeDigits is the minimum number of digits in a password. Omitted
	// means no requirement.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=32
	IncludeDigits *int32 `json:"includeDigits,omitempty"`

	// IncludeSpecial is the minimum number of special characters in a
	// password. Omitted means no requirement.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=32
	IncludeSpecial *int32 `json:"includeSpecial,omitempty"`

	// ValidDays is how many days a password stays valid before the user must
	// change it. Rauthy stamps the expiry on a password when it is set, so the
	// value applies to passwords set after the change: omitted means those do
	// not expire. Changing the policy does not touch the expiry dates already
	// stored with users' passwords; they stay until cleared separately.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=3650
	ValidDays *int32 `json:"validDays,omitempty"`

	// NotRecentlyUsed is how many of the user's previous passwords a new
	// password must differ from. Omitted means no requirement.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10
	NotRecentlyUsed *int32 `json:"notRecentlyUsed,omitempty"`
}

// PasswordPolicyValues is the password policy as Rauthy returned it after the
// last write.
type PasswordPolicyValues struct {
	LengthMin        int32  `json:"lengthMin,omitempty"`
	LengthMax        int32  `json:"lengthMax,omitempty"`
	IncludeLowerCase *int32 `json:"includeLowerCase,omitempty"`
	IncludeUpperCase *int32 `json:"includeUpperCase,omitempty"`
	IncludeDigits    *int32 `json:"includeDigits,omitempty"`
	IncludeSpecial   *int32 `json:"includeSpecial,omitempty"`
	ValidDays        *int32 `json:"validDays,omitempty"`
	NotRecentlyUsed  *int32 `json:"notRecentlyUsed,omitempty"`
}

// PasswordPolicyObservation records the last write of the policy to Rauthy.
// The provider cannot read the policy back, so this is what it wrote, not
// what Rauthy holds now.
type PasswordPolicyObservation struct {
	// AppliedHash is a hash of the forProvider and the backend that were last
	// written to Rauthy.
	// +optional
	AppliedHash string `json:"appliedHash,omitempty"`

	// AppliedAt is when the policy was last written to Rauthy.
	// +optional
	AppliedAt *metav1.Time `json:"appliedAt,omitempty"`

	// AppliedGeneration is the metadata.generation of this object at the last
	// write. The record is trusted only while the generation is unchanged.
	// +optional
	AppliedGeneration int64 `json:"appliedGeneration,omitempty"`

	// Policy is the policy Rauthy returned in answer to the last write.
	// +optional
	Policy *PasswordPolicyValues `json:"policy,omitempty"`
}

// A PasswordPolicySpec defines the desired state of a PasswordPolicy.
//
// Set providerConfigRef to the dedicated ClusterProviderConfig whose API key
// has the access group Secrets with the right Update. The inherited default,
// the ClusterProviderConfig named default, is the one the Clients use; its key
// lacks that right, so every write fails with 401 or 403.
//
// A PasswordPolicy has no connection details, so writeConnectionSecretToRef is
// refused. The policy is only ever written, never read back, so
// managementPolicies must be one of the sets crossplane-runtime supports that
// include Update, in any order: ["*"], or Observe and Update together with any
// of Create and LateInitialize, plus Delete only alongside Create. The empty
// list is admitted too and pauses the resource, but only while management
// policies are enabled (--enable-management-policies, the default). With them
// off the list is ignored and the provider keeps writing; pause with the
// crossplane.io/paused annotation instead.
// +kubebuilder:validation:XValidation:rule="!has(self.providerConfigRef) || self.providerConfigRef.kind == 'ClusterProviderConfig'",message="providerConfigRef.kind must be ClusterProviderConfig: this provider has no namespaced ProviderConfig"
// +kubebuilder:validation:XValidation:rule="!has(self.writeConnectionSecretToRef)",message="writeConnectionSecretToRef must not be set: a PasswordPolicy has no connection details"
// +kubebuilder:validation:XValidation:rule="!has(self.managementPolicies) || self.managementPolicies.all(p, p == '*') || (!('*' in self.managementPolicies) && 'Observe' in self.managementPolicies && 'Update' in self.managementPolicies)",message="managementPolicies must be [], ['*'] or include both Observe and Update without '*': a PasswordPolicy is only ever written"
// +kubebuilder:validation:XValidation:rule="!has(self.managementPolicies) || !('Delete' in self.managementPolicies) || 'Create' in self.managementPolicies",message="managementPolicies must not include Delete without Create: crossplane-runtime does not support that set"
type PasswordPolicySpec struct {
	xpv2.ManagedResourceSpec `json:",inline"`

	ForProvider PasswordPolicyParameters `json:"forProvider"`
}

// A PasswordPolicyStatus represents the observed state of a PasswordPolicy.
type PasswordPolicyStatus struct {
	xpv2.ManagedResourceStatus `json:",inline"`

	AtProvider PasswordPolicyObservation `json:"atProvider,omitempty"`

	// Backend is a fingerprint of the Rauthy instance whose policy this object
	// manages: a hash of its scheme, host and API root path, so no part of the
	// URL, which may carry a secret prefix, is published in status. A Rauthy
	// instance has a single password policy, so only one PasswordPolicy may
	// manage it.
	// +optional
	Backend string `json:"backend,omitempty"`
}

// +kubebuilder:object:root=true

// A PasswordPolicy is the password policy of a Rauthy instance. Rauthy holds
// exactly one, so there is one PasswordPolicy per instance.
//
// The resource is write-only. Rauthy 0.37.2 serves GET
// /auth/v1/password_policy only to a logged-in session, not to an API key, so
// the provider cannot observe the policy. It writes the full policy with PUT
// when the spec or the backend changes and again on a periodic resync. An edit
// made in the Rauthy admin UI stays in effect until the next write. Deleting a
// PasswordPolicy leaves the policy in Rauthy as it is.
//
// The API key needs the access group Secrets with the right Update. Give this
// resource a dedicated key in its own ClusterProviderConfig rather than
// widening the key the Clients use, and always name that config in
// providerConfigRef: the default one is the Clients'. Secrets: update is not
// narrow: it also lets the key regenerate any OIDC client's secret, rotate the
// JWKs and migrate the encryption key. Protect that key like an admin
// credential.
// +kubebuilder:printcolumn:name="READY",type="string",JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="SYNCED",type="string",JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="AGE",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories={crossplane,managed,rauthy}
type PasswordPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   PasswordPolicySpec   `json:"spec"`
	Status PasswordPolicyStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// PasswordPolicyList contains a list of PasswordPolicy.
type PasswordPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []PasswordPolicy `json:"items"`
}
