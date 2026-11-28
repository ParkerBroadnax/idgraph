// Package hashing turns raw identifiers into salted, one-way tokens before
// they are stored anywhere.
//
// It uses HMAC-SHA256 keyed with the salt rather than sha256(salt + value).
// HMAC is the standard construction for keyed hashing: it has a security
// proof, it is not exposed to length-extension attacks, and it avoids the
// ambiguity of plain concatenation. In conversation, "salted SHA-256" is a
// fair description; HMAC is how to do it correctly.
//
// The salt works like a secret key. The same salt must be used at ingest time
// and at bid time, or nothing will match. Without the salt, an attacker
// cannot hash a list of known emails and look for them in the data (a
// dictionary attack), which is the main risk for low-entropy identifiers
// such as emails and IPv4 addresses.
package hashing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/parkerbroadnax/idgraph/internal/ident"
)

// MinSaltLen is the shortest salt accepted, in bytes. 16 bytes (128 bits)
// is far beyond brute-force range.
const MinSaltLen = 16

// ErrShortSalt is returned by New when the salt is shorter than MinSaltLen.
var ErrShortSalt = fmt.Errorf("hashing: salt must be at least %d bytes", MinSaltLen)

// Hasher hashes identifiers with a fixed salt. It holds no mutable state,
// so one Hasher is safe for concurrent use by many goroutines.
type Hasher struct {
	key []byte
}

// New returns a Hasher keyed with salt. The salt is copied, so later changes
// to the caller's slice have no effect.
func New(salt []byte) (*Hasher, error) {
	if len(salt) < MinSaltLen {
		return nil, ErrShortSalt
	}
	return &Hasher{key: append([]byte(nil), salt...)}, nil
}

// Hash normalizes raw for type t and returns its lowercase hex HMAC-SHA256.
//
// The type is part of the MAC input, followed by a 0x00 separator. That is
// domain separation: the same string used as a CTV ID and as a MAID yields
// two unrelated hashes, so two different kinds of identifier can never
// collide by accident. The separator can't appear in a Type, so the encoding
// is unambiguous.
func (h *Hasher) Hash(t ident.Type, raw string) (string, error) {
	if h == nil {
		return "", errors.New("hashing: nil Hasher")
	}
	norm, err := ident.Normalize(t, raw)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, h.key)
	mac.Write([]byte(t)) // hash.Hash.Write never returns an error
	mac.Write([]byte{0})
	mac.Write([]byte(norm))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// HashIdentifier is Hash wrapped to return an ident.Hashed.
func (h *Hasher) HashIdentifier(t ident.Type, raw string) (ident.Hashed, error) {
	v, err := h.Hash(t, raw)
	if err != nil {
		return ident.Hashed{}, err
	}
	return ident.Hashed{Type: t, Value: v}, nil
}
