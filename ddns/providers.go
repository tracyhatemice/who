package ddns

import "strings"

// CredentialFieldSpec describes a single credential attribute required or accepted by a DDNS provider.
type CredentialFieldSpec struct {
	Key      string
	Label    string
	Secret   bool
	Required bool
}

// ProviderSpec describes a supported DDNS provider and its credential schema.
type ProviderSpec struct {
	ID               string
	Label            string
	ZoneIDRequired   bool
	ZoneIDLabel      string
	CredentialFields []CredentialFieldSpec
}

var providerRegistry = []ProviderSpec{
	{
		ID:             "route53",
		Label:          "AWS Route53",
		ZoneIDRequired: true,
		ZoneIDLabel:    "Hosted Zone ID",
		CredentialFields: []CredentialFieldSpec{
			{
				Key:      "access_key",
				Label:    "AWS Access Key ID",
				Secret:   false,
				Required: true,
			},
			{
				Key:      "secret_key",
				Label:    "AWS Secret Access Key",
				Secret:   true,
				Required: true,
			},
		},
	},
}

func cloneProviderSpec(src ProviderSpec) ProviderSpec {
	fields := make([]CredentialFieldSpec, len(src.CredentialFields))
	copy(fields, src.CredentialFields)
	src.CredentialFields = fields
	return src
}

// Providers returns defensive copies of all registered DDNS provider descriptors.
func Providers() []ProviderSpec {
	out := make([]ProviderSpec, len(providerRegistry))
	for i := range providerRegistry {
		out[i] = cloneProviderSpec(providerRegistry[i])
	}
	return out
}

// LookupProviderSpec looks up a registered DDNS provider descriptor by case-insensitive ID.
func LookupProviderSpec(id string) (ProviderSpec, bool) {
	clean := strings.ToLower(strings.TrimSpace(id))
	for i := range providerRegistry {
		if providerRegistry[i].ID == clean {
			return cloneProviderSpec(providerRegistry[i]), true
		}
	}
	return ProviderSpec{}, false
}

// MaskCredentials returns a copy of creds where only fields explicitly marked Secret: false
// in the provider's spec remain in cleartext; all other non-empty values are replaced with mask.
func MaskCredentials(provider string, creds map[string]string, mask string) map[string]string {
	out := make(map[string]string, len(creds))
	nonSecret := make(map[string]bool)
	if spec, ok := LookupProviderSpec(provider); ok {
		for _, f := range spec.CredentialFields {
			if !f.Secret {
				nonSecret[f.Key] = true
			}
		}
	}
	for k, v := range creds {
		switch {
		case nonSecret[k]:
			out[k] = v
		case v == "":
			out[k] = ""
		default:
			out[k] = mask
		}
	}
	return out
}
