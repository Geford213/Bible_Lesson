package config

import "testing"

func TestParseBootstrapAdminConfig(t *testing.T) {
	email, password, err := parseBootstrapAdminConfig(" ADMIN@LOCALHOST.TEST ", "correct-horse-battery")
	if err != nil {
		t.Fatalf("parse valid bootstrap configuration: %v", err)
	}
	if email != "admin@localhost.test" || password != "correct-horse-battery" {
		t.Fatalf("unexpected bootstrap configuration: email=%q password-preserved=%v", email, password == "correct-horse-battery")
	}
}

func TestParseBootstrapAdminConfigAllowsDisabledAndRejectsPartialOrWeakValues(t *testing.T) {
	email, password, err := parseBootstrapAdminConfig("", "")
	if err != nil || email != "" || password != "" {
		t.Fatalf("empty bootstrap config should be disabled: email=%q password=%q err=%v", email, password, err)
	}

	for _, testCase := range []struct {
		email    string
		password string
	}{
		{email: "admin@localhost.test", password: ""},
		{email: "", password: "correct-horse-battery"},
		{email: "not-an-email", password: "correct-horse-battery"},
		{email: "admin@localhost.test", password: "1234567"},
	} {
		if _, _, err := parseBootstrapAdminConfig(testCase.email, testCase.password); err == nil {
			t.Fatalf("expected invalid bootstrap configuration to fail: email=%q", testCase.email)
		}
	}
}
