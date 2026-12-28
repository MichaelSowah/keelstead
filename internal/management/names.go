// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"io"
	"slices"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/site"
)

// The actions of the screen Domains.
const (
	AddNames             = "domain-add"
	EditNames            = "domain-edit"
	RemoveNames          = "domain-remove"
	ChangeMainName       = "domain-main"
	InstallCertificate   = "certificate-install"
	AutomaticCertificate = "certificate-automatic"
)

// How a further name answers.
const (
	NameRedirects = "redirect"
	NameServes    = "serve"
)

// NameAction reports a change of the names or certificates of a site.
func NameAction(op string) bool {
	switch op {
	case AddNames, EditNames, RemoveNames, ChangeMainName, InstallCertificate, AutomaticCertificate:
		return true
	}
	return false
}

// NameReview is what the review says about one name. Refused is the reason why
// this name cannot be used, or empty.
type NameReview struct {
	Name string `json:"name"`
	// DNS is "here", "elsewhere", "missing" or "unknown". It is empty when the
	// action does not depend on it.
	DNS     string `json:"dns,omitempty"`
	Refused string `json:"refused,omitempty"`
	// Source is "imported" for a new name that a certificate in use lists. It
	// uses that certificate from the start.
	Source string `json:"source,omitempty"`
}

// CertificateReview describes a checked certificate. It never holds the key.
type CertificateReview struct {
	Issuer      string `json:"issuer"`
	ValidFrom   string `json:"validFrom"`
	ExpiresAt   string `json:"expiresAt"`
	Fingerprint string `json:"fingerprint"`
	// Covered are the names of this site that will use it, and Missing the
	// chosen ones that it does not fit.
	Covered []string `json:"covered"`
	Missing []string `json:"missing"`
	Trusted bool     `json:"trusted"`
}

// Refused is the reason why nobody can send this reviewed change, or empty.
func Refused(p DeploymentPlan) string {
	for _, n := range p.Names {
		if n.Refused != "" {
			return n.Refused
		}
	}
	if p.Certificate != nil && len(p.Certificate.Missing) > 0 {
		return "not_covered"
	}
	if p.Copy != nil {
		return p.Copy.Refusal
	}
	return ""
}

// maxCertificateBody fits certificate.MaxInput with escaped line ends, and
// itself fits MaxSettingFrame.
const maxCertificateBody = 96 << 10

// readOnce reads a body with a private key into one buffer. io.ReadAll moves to
// a larger one several times and leaves the old ones behind.
func readOnce(r io.Reader) ([]byte, error) {
	data := make([]byte, maxCertificateBody+1)
	n, err := io.ReadFull(r, data)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	return data[:n], err
}

// certificateAction reports whether a body may carry a private key.
func certificateAction(action string) bool { return action == InstallCertificate+"_preview" }

// ValidNames checks the names of a request. All stands for every name of the
// site and is only for certificates.
func ValidNames(op string, in Selection) bool {
	if in.All {
		return len(in.Names) == 0 && (op == InstallCertificate || op == AutomaticCertificate)
	}
	most := site.MaxNames
	switch op {
	case ChangeMainName:
		most = 1
	case InstallCertificate, AutomaticCertificate:
		most++ // The main name too.
	}
	if len(in.Names) == 0 || len(in.Names) > most {
		return false
	}
	for i, n := range in.Names {
		if name, err := site.Domain(n); err != nil || name != n || slices.Contains(in.Names[:i], n) {
			return false
		}
		if site.CheckCustomerDomain(n) != nil && (op == AddNames || op == ChangeMainName) {
			return false
		}
	}
	return true
}

func parseNames(op string, preview bool, raw []byte) (in Confirmation, ok bool) {
	var body struct {
		Confirmation
		Key         *string `json:"key"`
		Certificate *string `json:"certificate"`
		Chain       *string `json:"chain"`
	}
	limit := 8192 // 21 names of the greatest length.
	if op == InstallCertificate && preview {
		limit = maxCertificateBody
	}
	f := exactFields(raw, limit, &body)
	if f == nil {
		return in, false
	}
	in = body.Confirmation
	take := func(key string) bool { found := f[key]; delete(f, key); return found }
	if !preview {
		if !take("expectedRevision") || in.Expected < 0 || !take("planDigest") || !PlanHash.MatchString(in.Plan) || take("typedDomain") && in.Domain == "" {
			return in, false
		}
	}
	if take("names") == take("all") || !ValidNames(op, in.Selection) {
		return in, false
	}
	switch op {
	case AddNames, EditNames:
		ok = take("mode") && (in.Mode == NameRedirects || in.Mode == NameServes)
	case InstallCertificate:
		if !preview {
			ok = take("draftId") && backup.ValidID(in.Draft)
			break
		}
		if ok = take("key") && take("certificate"); !ok {
			break
		}
		entered := certificate.Input{Key: []byte(*body.Key), Certificate: []byte(*body.Certificate)}
		if take("chain") {
			entered.Chain = []byte(*body.Chain)
		}
		in.Certificate = &entered
		ok = len(entered.Key)+len(entered.Certificate)+len(entered.Chain) <= certificate.MaxInput
	default:
		ok = true
	}
	if ok = ok && len(f) == 0; !ok && in.Certificate != nil {
		in.Certificate.Clear()
		in.Certificate = nil
	}
	return in, ok
}

// certificateTooLarge tells a body over the limit from a wrong one.
func certificateTooLarge(raw []byte) bool {
	return len(raw) > maxCertificateBody || len(bytes.TrimSpace(raw)) > certificate.MaxInput
}
