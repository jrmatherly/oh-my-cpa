package config

import (
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
)

// CompanyConfig is how people sign in with a company account, over OpenID Connect.
type CompanyConfig struct {
	Issuer         string
	ClientID       string
	ClientSecret   string
	Scopes         []string
	GroupsClaim    string
	EmailClaim     string
	AdminGroups    []string
	OperatorGroups []string
	AuditorGroups  []string
	UserGroups     []string
}

// loadCompanyConfig returns nil when company sign-in is off, and says why when that is not
// what the settings ask for. It is no error: a wrong setting here must not stop the console,
// because the management key still works.
func loadCompanyConfig(publicURL, managementKey string) (company *CompanyConfig, problem string) {
	company = &CompanyConfig{
		// Compared exactly with what the provider calls itself, so a trailing slash stays.
		Issuer:         strings.TrimSpace(os.Getenv("OMCPA_OIDC_ISSUER")),
		ClientID:       strings.TrimSpace(os.Getenv("OMCPA_OIDC_CLIENT_ID")),
		ClientSecret:   strings.TrimSpace(os.Getenv("OMCPA_OIDC_CLIENT_SECRET")),
		Scopes:         strings.Fields(envOr("OMCPA_OIDC_SCOPES", "openid profile email")),
		GroupsClaim:    envOr("OMCPA_OIDC_GROUPS_CLAIM", "groups"),
		EmailClaim:     envOr("OMCPA_OIDC_EMAIL_CLAIM", "email"),
		AdminGroups:    groupNames("OMCPA_OIDC_ADMIN_GROUPS"),
		OperatorGroups: groupNames("OMCPA_OIDC_OPERATOR_GROUPS"),
		AuditorGroups:  groupNames("OMCPA_OIDC_AUDITOR_GROUPS"),
		UserGroups:     groupNames("OMCPA_OIDC_USER_GROUPS"),
	}
	if company.Issuer == "" {
		return nil, ""
	}
	if !slices.Contains(company.Scopes, "openid") {
		// Without it, a provider returns no ID token at all.
		company.Scopes = append([]string{"openid"}, company.Scopes...)
	}
	switch {
	case !isSafeIssuer(company.Issuer):
		return nil, "OMCPA_OIDC_ISSUER must be an https address, or an http address on this machine"
	case company.ClientID == "":
		return nil, "OMCPA_OIDC_CLIENT_ID is missing"
	case company.ClientSecret == "":
		return nil, "OMCPA_OIDC_CLIENT_SECRET is missing"
	case len(company.AdminGroups)+len(company.OperatorGroups)+len(company.AuditorGroups)+len(company.UserGroups) == 0:
		return nil, "OMCPA_OIDC_ADMIN_GROUPS, OMCPA_OIDC_OPERATOR_GROUPS, OMCPA_OIDC_AUDITOR_GROUPS or OMCPA_OIDC_USER_GROUPS must name a group"
	case !isWebAddress(publicURL):
		return nil, "OMCPA_PUBLIC_URL must be the full address of the console, with http:// or https://"
	case managementKey == "":
		return nil, "OMCPA_CPA_MANAGEMENT_KEY is missing, and it signs the session cookie"
	}
	return company, ""
}

func groupNames(name string) []string {
	var names []string
	for part := range strings.SplitSeq(os.Getenv(name), ",") {
		if part = strings.TrimSpace(part); part != "" {
			names = append(names, part)
		}
	}
	return names
}

func isWebAddress(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != ""
}

func isSafeIssuer(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || !isWebAddress(value) {
		return false
	}
	ip := net.ParseIP(parsed.Hostname())
	return parsed.Scheme == "https" || parsed.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
}
