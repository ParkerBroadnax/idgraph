// Package ident defines identifier types and the normalization rules applied
// before an identifier is hashed.
//
// Normalization matters for match rate: "Alice@Example.com " and
// "alice@example.com" are the same person, but they hash to different values
// unless both are first reduced to one canonical form.
package ident

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Type is the kind of identifier. The string value is part of the hash input
// (see package hashing), so changing a value changes every hash of that type.
type Type string

// Supported identifier types.
const (
	Email Type = "email" // hashed email address
	CTV   Type = "ctv"   // connected-TV device ID
	MAID  Type = "maid"  // mobile advertising ID (IDFA / AAID)
	IP    Type = "ip"    // household IP address
)

// All lists every supported type in a stable order.
var All = []Type{Email, CTV, MAID, IP}

// Valid reports whether t is a supported type.
func (t Type) Valid() bool {
	switch t {
	case Email, CTV, MAID, IP:
		return true
	}
	return false
}

// ErrEmpty is returned when an identifier is blank after trimming.
var ErrEmpty = errors.New("ident: empty identifier")

// Normalize returns the canonical form of raw for type t.
//
//   - email: trimmed and lowercased
//   - ctv, maid: trimmed and lowercased (device IDs are case-insensitive UUIDs)
//   - ip: parsed and re-printed, so "010.0.0.1"-style variants are rejected
//     and IPv6 is compressed to one form
func Normalize(t Type, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrEmpty
	}
	switch t {
	case Email:
		s = strings.ToLower(s)
		if at := strings.IndexByte(s, '@'); at <= 0 || at == len(s)-1 {
			return "", fmt.Errorf("ident: malformed email %q", raw)
		}
		return s, nil
	case CTV, MAID:
		return strings.ToLower(s), nil
	case IP:
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return "", fmt.Errorf("ident: malformed ip %q: %w", raw, err)
		}
		return addr.Unmap().String(), nil
	default:
		return "", fmt.Errorf("ident: unknown type %q", t)
	}
}

// Hashed is an identifier after hashing. It is the only form of an
// identifier that leaves the generator or enters the identity graph.
type Hashed struct {
	Type  Type   `json:"type"`
	Value string `json:"value"` // lowercase hex HMAC-SHA256
}
