package config

import (
	"slices"
	"strings"
	"testing"
)

func TestCompanySettings(t *testing.T) {
	complete := map[string]string{
		"OMCPA_OIDC_ISSUER": "https://id.example.test/tenant/", "OMCPA_OIDC_CLIENT_ID": "console",
		"OMCPA_OIDC_CLIENT_SECRET": "secret-marker", "OMCPA_OIDC_OPERATOR_GROUPS": " ops , on call ,",
		"OMCPA_PUBLIC_URL": "https://omc.example.test", "OMCPA_CPA_MANAGEMENT_KEY": "key",
	}
	for name, test := range map[string]struct {
		change  map[string]string
		isOn    bool
		problem string // a part of it, empty for none
	}{
		"complete":                    {isOn: true},
		"no issuer":                   {change: map[string]string{"OMCPA_OIDC_ISSUER": ""}},
		"no client ID":                {change: map[string]string{"OMCPA_OIDC_CLIENT_ID": ""}, problem: "OMCPA_OIDC_CLIENT_ID"},
		"no client secret":            {change: map[string]string{"OMCPA_OIDC_CLIENT_SECRET": ""}, problem: "OMCPA_OIDC_CLIENT_SECRET"},
		"no group for any role":       {change: map[string]string{"OMCPA_OIDC_OPERATOR_GROUPS": " , "}, problem: "OMCPA_OIDC_USER_GROUPS"},
		"a group for Users alone":     {change: map[string]string{"OMCPA_OIDC_OPERATOR_GROUPS": "", "OMCPA_OIDC_USER_GROUPS": "staff"}, isOn: true},
		"no public address":           {change: map[string]string{"OMCPA_PUBLIC_URL": ""}, problem: "OMCPA_PUBLIC_URL"},
		"a public address, no scheme": {change: map[string]string{"OMCPA_PUBLIC_URL": "omc.example.test"}, problem: "OMCPA_PUBLIC_URL"},
		"no management key":           {change: map[string]string{"OMCPA_CPA_MANAGEMENT_KEY": ""}, problem: "OMCPA_CPA_MANAGEMENT_KEY"},
		"a plain HTTP issuer":         {change: map[string]string{"OMCPA_OIDC_ISSUER": "http://id.example.test"}, problem: "OMCPA_OIDC_ISSUER"},
		"an issuer on loopback":       {change: map[string]string{"OMCPA_OIDC_ISSUER": "http://127.0.0.1:5556/dex"}, isOn: true},
		"an issuer on localhost":      {change: map[string]string{"OMCPA_OIDC_ISSUER": "http://localhost:5556"}, isOn: true},
		"the demo":                    {change: map[string]string{"OMCPA_DEMO_MODE": "true"}},
	} {
		t.Run(name, func(t *testing.T) {
			clearConfigEnv(t)
			for _, values := range []map[string]string{complete, test.change} {
				for key, value := range values {
					t.Setenv(key, value)
				}
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("company sign-in stopped the start: %v", err)
			}
			if (cfg.Company != nil) != test.isOn {
				t.Errorf("company = %+v", cfg.Company)
			}
			if (cfg.CompanyProblem == "") != (test.problem == "") || !strings.Contains(cfg.CompanyProblem, test.problem) || strings.Contains(cfg.CompanyProblem, "secret-marker") {
				t.Errorf("problem = %q", cfg.CompanyProblem)
			}
		})
	}

	clearConfigEnv(t)
	for key, value := range complete {
		t.Setenv(key, value)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	company := cfg.Company
	if company.Issuer != "https://id.example.test/tenant/" {
		t.Errorf("the issuer changed: %q", company.Issuer)
	}
	if !slices.Equal(company.OperatorGroups, []string{"ops", "on call"}) || !slices.Equal(company.Scopes, []string{"openid", "profile", "email"}) ||
		company.GroupsClaim != "groups" || company.EmailClaim != "email" {
		t.Errorf("company = %+v", company)
	}
	if company.UserGroups != nil {
		t.Errorf("User groups nobody set: %v", company.UserGroups)
	}
	t.Setenv("OMCPA_OIDC_USER_GROUPS", "staff, all hands")
	t.Setenv("OMCPA_OIDC_SCOPES", "groups email")
	if cfg, err = Load(); err != nil || !slices.Equal(cfg.Company.Scopes, []string{"openid", "groups", "email"}) || !slices.Equal(cfg.Company.UserGroups, []string{"staff", "all hands"}) {
		t.Errorf("company = %+v, %v", cfg.Company, err)
	}
}
