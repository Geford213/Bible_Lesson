package telegram

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWebAppVerifierReturnsOnlyVerifiedUserAndReplayDigest(t *testing.T) {
	const botToken = "123456:example-token"
	issuedAt := time.Unix(1_800_000_000, 0)
	initData := signedInitData(botToken, issuedAt, `{"id":12345,"first_name":"Ada","last_name":"Lovelace","username":"ada","language_code":"en"}`)

	verified, err := NewWebAppVerifier(botToken).Verify(context.Background(), initData)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if verified.User.ID != 12345 || verified.User.FirstName != "Ada" || verified.User.Username != "ada" {
		t.Fatalf("unexpected verified user: %+v", verified.User)
	}
	if !verified.AuthDate.Equal(issuedAt) {
		t.Fatalf("auth date = %v, want %v", verified.AuthDate, issuedAt)
	}
	if verified.ReplayDigest == ([32]byte{}) {
		t.Fatal("replay digest must not be empty")
	}
}

func TestWebAppVerifierRejectsTamperedDataAndWrongToken(t *testing.T) {
	const botToken = "123456:example-token"
	issuedAt := time.Unix(1_800_000_000, 0)
	initData := signedInitData(botToken, issuedAt, `{"id":12345,"first_name":"Ada"}`)

	tampered := strings.Replace(initData, "Ada", "Eve", 1)
	testCases := map[string]struct {
		raw      string
		botToken string
	}{
		"tampered":  {raw: tampered, botToken: botToken},
		"wrong bot": {raw: initData, botToken: "another-token"},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewWebAppVerifier(testCase.botToken).Verify(context.Background(), testCase.raw); err == nil {
				t.Fatal("Verify() accepted invalid signature")
			}
		})
	}
}

func TestWebAppVerifierRejectsDuplicateParametersAndInvalidUser(t *testing.T) {
	const botToken = "123456:example-token"
	issuedAt := time.Unix(1_800_000_000, 0)
	valid := signedInitData(botToken, issuedAt, `{"id":12345}`)

	testCases := map[string]string{
		"duplicate auth_date": valid + "&auth_date=" + strconv.FormatInt(issuedAt.Unix(), 10),
		"invalid user":        signedInitData(botToken, issuedAt, `{"id":0}`),
		"missing user":        signedInitData(botToken, issuedAt, ""),
	}
	for name, input := range testCases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewWebAppVerifier(botToken).Verify(context.Background(), input); err == nil {
				t.Fatal("Verify() accepted malformed initData")
			}
		})
	}
}

func signedInitData(botToken string, issuedAt time.Time, userJSON string) string {
	values := url.Values{
		"auth_date": {strconv.FormatInt(issuedAt.Unix(), 10)},
		"user":      {userJSON},
		"query_id":  {"AAEAAAE"},
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+values.Get(key))
	}
	dataCheckString := strings.Join(pairs, "\n")

	secret := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secret.Write([]byte(botToken))
	check := hmac.New(sha256.New, secret.Sum(nil))
	_, _ = check.Write([]byte(dataCheckString))
	values.Set("hash", hex.EncodeToString(check.Sum(nil)))
	return values.Encode()
}
