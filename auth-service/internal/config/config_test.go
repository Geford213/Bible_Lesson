package config

import (
	"encoding/base64"
	"testing"
)

func TestDecodeMFAEncryptionKey(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}

	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "standard base64", value: base64.StdEncoding.EncodeToString(key)},
		{name: "raw base64", value: base64.RawStdEncoding.EncodeToString(key)},
		{name: "missing", value: "", wantErr: true},
		{name: "wrong key length", value: base64.StdEncoding.EncodeToString(key[:31]), wantErr: true},
		{name: "malformed", value: "not-a-base64-key", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := decodeMFAEncryptionKey(test.value)
			if (err != nil) != test.wantErr {
				t.Fatalf("decodeMFAEncryptionKey() error = %v, wantErr %t", err, test.wantErr)
			}
			if err == nil && string(got) != string(key) {
				t.Fatal("decoded key mismatch")
			}
		})
	}
}
