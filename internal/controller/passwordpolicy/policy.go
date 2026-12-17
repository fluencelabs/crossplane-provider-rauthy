package passwordpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/fluencelabs/rauthy-go"

	"github.com/fluencelabs/crossplane-provider-rauthy/apis/v1alpha1"
)

// hashDomain separates the applied hash from every other hash the provider
// makes. Bump it when the meaning of the hashed body changes.
const hashDomain = "rauthy-password-policy-v1"

// request is the whole policy the PUT sends for p. An omitted optional field
// becomes an explicit null, which Rauthy takes as "no such requirement".
func request(p *v1alpha1.PasswordPolicyParameters) rauthy.PasswordPolicy {
	return rauthy.PasswordPolicy{
		LengthMin:        p.LengthMin,
		LengthMax:        p.LengthMax,
		IncludeLowerCase: copyInt(p.IncludeLowerCase),
		IncludeUpperCase: copyInt(p.IncludeUpperCase),
		IncludeDigits:    copyInt(p.IncludeDigits),
		IncludeSpecial:   copyInt(p.IncludeSpecial),
		ValidDays:        copyInt(p.ValidDays),
		NotRecentlyUsed:  copyInt(p.NotRecentlyUsed),
	}
}

// values is the policy Rauthy returned, as status records it.
func values(p *rauthy.PasswordPolicy) *v1alpha1.PasswordPolicyValues {
	return &v1alpha1.PasswordPolicyValues{
		LengthMin:        p.LengthMin,
		LengthMax:        p.LengthMax,
		IncludeLowerCase: copyInt(p.IncludeLowerCase),
		IncludeUpperCase: copyInt(p.IncludeUpperCase),
		IncludeDigits:    copyInt(p.IncludeDigits),
		IncludeSpecial:   copyInt(p.IncludeSpecial),
		ValidDays:        copyInt(p.ValidDays),
		NotRecentlyUsed:  copyInt(p.NotRecentlyUsed),
	}
}

// fromValues is the policy status records, in the shape of a request; nil is
// the zero policy, which matches no valid spec.
func fromValues(v *v1alpha1.PasswordPolicyValues) rauthy.PasswordPolicy {
	if v == nil {
		return rauthy.PasswordPolicy{}
	}
	return rauthy.PasswordPolicy{
		LengthMin:        v.LengthMin,
		LengthMax:        v.LengthMax,
		IncludeLowerCase: v.IncludeLowerCase,
		IncludeUpperCase: v.IncludeUpperCase,
		IncludeDigits:    v.IncludeDigits,
		IncludeSpecial:   v.IncludeSpecial,
		ValidDays:        v.ValidDays,
		NotRecentlyUsed:  v.NotRecentlyUsed,
	}
}

// appliedHash names one write: the PUT body for one Rauthy instance. The body
// is hashed as JSON, the encoding the PUT sends it in.
func appliedHash(backend string, req rauthy.PasswordPolicy) string {
	body, err := json.Marshal(req)
	if err != nil {
		panic(err) // A struct of integers always encodes.
	}
	h := sha256.New()
	h.Write([]byte(hashDomain + "\x00" + backend + "\x00"))
	h.Write(body)
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// differences names the spec fields whose value in got differs from want.
func differences(want, got rauthy.PasswordPolicy) []string {
	var out []string
	if want.LengthMin != got.LengthMin {
		out = append(out, "lengthMin")
	}
	if want.LengthMax != got.LengthMax {
		out = append(out, "lengthMax")
	}
	for _, f := range []struct {
		name      string
		want, got *int32
	}{
		{"includeLowerCase", want.IncludeLowerCase, got.IncludeLowerCase},
		{"includeUpperCase", want.IncludeUpperCase, got.IncludeUpperCase},
		{"includeDigits", want.IncludeDigits, got.IncludeDigits},
		{"includeSpecial", want.IncludeSpecial, got.IncludeSpecial},
		{"validDays", want.ValidDays, got.ValidDays},
		{"notRecentlyUsed", want.NotRecentlyUsed, got.NotRecentlyUsed},
	} {
		if !sameInt(f.want, f.got) {
			out = append(out, f.name)
		}
	}
	return out
}

func sameInt(a, b *int32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func copyInt(p *int32) *int32 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
