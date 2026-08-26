package main

import "testing"

func TestLoadConfig(t *testing.T) {
	validToken := "0123456789abcdef0123456789abcdef"
	tests := map[string]struct {
		feedURL string
		token   string
		wantErr bool
	}{
		"valid":        {"https://example.invalid/private/token/feed", validToken, false},
		"missing URL":  {"", validToken, true},
		"HTTP URL":     {"http://example.invalid/feed", validToken, true},
		"URL userinfo": {"https://user@example.invalid/feed", validToken, true},
		"URL fragment": {"https://example.invalid/feed#secret", validToken, true},
		"short token":  {"https://example.invalid/feed", "too-short", true},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PAGERDUTY_ICS_URL", test.feedURL)
			t.Setenv("PUBLIC_TOKEN", test.token)
			_, err := loadConfig()
			if (err != nil) != test.wantErr {
				t.Fatalf("loadConfig() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}
