package ident

import (
	"errors"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		name    string
		typ     Type
		raw     string
		want    string
		wantErr bool
	}{
		{"email lowercased and trimmed", Email, "  Alice@Example.COM ", "alice@example.com", false},
		{"email missing at", Email, "alice.example.com", "", true},
		{"email missing local part", Email, "@example.com", "", true},
		{"email missing domain", Email, "alice@", "", true},
		{"maid lowercased", MAID, "6D92078A-8246-4BA4-AE5B-76104861E7DC", "6d92078a-8246-4ba4-ae5b-76104861e7dc", false},
		{"ctv trimmed", CTV, "\tabc-123\n", "abc-123", false},
		{"ipv4 canonical", IP, " 10.0.0.1 ", "10.0.0.1", false},
		{"ipv4-mapped ipv6 unmapped", IP, "::ffff:10.0.0.1", "10.0.0.1", false},
		{"ipv6 compressed", IP, "2001:0db8:0000:0000:0000:0000:0000:0001", "2001:db8::1", false},
		{"ip leading zeros rejected", IP, "010.0.0.1", "", true},
		{"ip garbage", IP, "not-an-ip", "", true},
		{"empty", Email, "   ", "", true},
		{"unknown type", Type("phone"), "555", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Normalize(tt.typ, tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Normalize(%q, %q) err = %v, wantErr %v", tt.typ, tt.raw, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("Normalize(%q, %q) = %q, want %q", tt.typ, tt.raw, got, tt.want)
			}
		})
	}
}

func TestNormalizeEmptyIsErrEmpty(t *testing.T) {
	if _, err := Normalize(Email, ""); !errors.Is(err, ErrEmpty) {
		t.Fatalf("err = %v, want ErrEmpty", err)
	}
}

func TestValid(t *testing.T) {
	for _, typ := range All {
		if !typ.Valid() {
			t.Errorf("%q.Valid() = false", typ)
		}
	}
	if Type("phone").Valid() {
		t.Error(`"phone".Valid() = true`)
	}
}
