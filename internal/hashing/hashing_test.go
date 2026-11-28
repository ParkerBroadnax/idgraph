package hashing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"

	"github.com/parkerbroadnax/idgraph/internal/ident"
)

var testSalt = []byte("test-salt-0123456789abcdef")

func mustNew(t testing.TB, salt []byte) *Hasher {
	t.Helper()
	h, err := New(salt)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestNewRejectsShortSalt(t *testing.T) {
	for _, salt := range [][]byte{nil, {}, []byte("short")} {
		if _, err := New(salt); !errors.Is(err, ErrShortSalt) {
			t.Errorf("New(%q) err = %v, want ErrShortSalt", salt, err)
		}
	}
}

func TestNewCopiesSalt(t *testing.T) {
	salt := append([]byte(nil), testSalt...)
	h := mustNew(t, salt)
	before, _ := h.Hash(ident.Email, "a@example.com")
	salt[0] ^= 0xff // caller mutates their slice
	after, _ := h.Hash(ident.Email, "a@example.com")
	if before != after {
		t.Fatal("Hasher changed when the caller's salt slice was mutated")
	}
}

// TestHashKnownAnswer pins the exact construction so that a refactor can't
// silently change every hash (which would break matching against data that
// was already ingested).
func TestHashKnownAnswer(t *testing.T) {
	h := mustNew(t, testSalt)
	got, err := h.Hash(ident.Email, "  Alice@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, testSalt)
	mac.Write([]byte("email\x00alice@example.com"))
	want := hex.EncodeToString(mac.Sum(nil))
	if got != want {
		t.Fatalf("Hash = %s, want %s", got, want)
	}
	if len(got) != 64 {
		t.Fatalf("len = %d, want 64 hex chars", len(got))
	}
}

func TestHashProperties(t *testing.T) {
	h := mustNew(t, testSalt)
	other := mustNew(t, []byte("a-completely-different-salt"))

	hash := func(h *Hasher, typ ident.Type, raw string) string {
		t.Helper()
		v, err := h.Hash(typ, raw)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	const id = "6d92078a-8246-4ba4-ae5b-76104861e7dc"
	t.Run("deterministic", func(t *testing.T) {
		first, second := hash(h, ident.MAID, id), hash(h, ident.MAID, id)
		if first != second {
			t.Fatal("same input hashed differently")
		}
	})
	t.Run("normalization variants collide", func(t *testing.T) {
		if hash(h, ident.Email, "BOB@example.com ") != hash(h, ident.Email, "bob@example.com") {
			t.Fatal("equivalent emails hashed differently")
		}
	})
	t.Run("salt changes output", func(t *testing.T) {
		if hash(h, ident.MAID, id) == hash(other, ident.MAID, id) {
			t.Fatal("different salts produced the same hash")
		}
	})
	t.Run("type is domain-separated", func(t *testing.T) {
		if hash(h, ident.MAID, id) == hash(h, ident.CTV, id) {
			t.Fatal("same value under two types produced the same hash")
		}
	})
}

func TestHashRejectsInvalid(t *testing.T) {
	h := mustNew(t, testSalt)
	if _, err := h.Hash(ident.IP, "999.0.0.1"); err == nil {
		t.Error("expected error for bad IP")
	}
	if _, err := h.Hash(ident.Type("phone"), "555"); err == nil {
		t.Error("expected error for unknown type")
	}
	var nilH *Hasher
	if _, err := nilH.Hash(ident.Email, "a@example.com"); err == nil {
		t.Error("expected error for nil Hasher")
	}
}

// TestHashConcurrent runs under -race in CI to show Hasher is safe to share.
func TestHashConcurrent(t *testing.T) {
	h := mustNew(t, testSalt)
	want, _ := h.Hash(ident.Email, "shared@example.com")
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if got, _ := h.Hash(ident.Email, "shared@example.com"); got != want {
					errs <- got
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for got := range errs {
		t.Errorf("concurrent Hash = %s, want %s", got, want)
	}
}

func BenchmarkHash(b *testing.B) {
	h := mustNew(b, testSalt)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := h.Hash(ident.Email, "alice@example.com"); err != nil {
			b.Fatal(err)
		}
	}
}
