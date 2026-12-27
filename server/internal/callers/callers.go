// Package callers authenticates MCP callers: static bearer tokens, one per caller, of which the
// server holds only sha256 hashes. Three roles: an interviewer (its name is the agentId, the only
// caller allowed open_desktop), an agent (its name picks its own browser) and an MCP Apps host (aos-ui's fallback; app-only tools, identity
// from the handle). This package never logs or returns token material.
package callers

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Role is what a caller may do. A client with one key for its agent and its view has two.
type Role int

const (
	Interviewer Role = 1 << iota
	Host
	Agent
)

// Has says whether r includes role.
func (r Role) Has(role Role) bool { return r&role != 0 }

type Caller struct {
	Name string
	Role Role
}

var (
	nameRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type entry struct {
	caller Caller
	hash   []byte
}

type Set struct{ entries []entry }

// Parse reads "<name>:<sha256-hex>,…" lists for every role. A name may appear once across all of them.
func Parse(interviewers, hosts, agents string) (*Set, error) {
	s := &Set{}
	seen := map[string]int{} // a caller's place in entries
	for _, part := range []struct {
		list string
		role Role
		env  string
	}{{interviewers, Interviewer, "AOS_DESKTOP_MCP_CLIENTS"}, {hosts, Host, "AOS_DESKTOP_MCP_HOSTS"}, {agents, Agent, "AOS_DESKTOP_MCP_AGENTS"}} {
		for item := range strings.SplitSeq(part.list, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			name, hash, ok := strings.Cut(item, ":")
			if !ok || !nameRe.MatchString(name) || !hashRe.MatchString(hash) {
				return nil, fmt.Errorf("%s: each entry must be <name>:<sha256 hex>, name [a-z0-9-]{1,64}", part.env)
			}
			raw, _ := hex.DecodeString(hash)
			if i, ok := seen[name]; ok {
				e := &s.entries[i]
				if e.caller.Role.Has(part.role) || !bytes.Equal(e.hash, raw) {
					return nil, fmt.Errorf("%s: caller %q listed twice", part.env, name)
				}
				e.caller.Role |= part.role
				continue
			}
			seen[name] = len(s.entries)
			s.entries = append(s.entries, entry{caller: Caller{Name: name, Role: part.role}, hash: raw})
		}
	}
	return s, nil
}

func (s *Set) Len() int { return len(s.entries) }

// Verify maps a presented token to its caller. Every entry is compared (constant time each), so
// timing does not reveal which entry matched.
func (s *Set) Verify(token string) (Caller, bool) {
	if token == "" {
		return Caller{}, false
	}
	sum := sha256.Sum256([]byte(token))
	var found Caller
	ok := false
	for _, e := range s.entries {
		if subtle.ConstantTimeCompare(sum[:], e.hash) == 1 {
			found, ok = e.caller, true
		}
	}
	return found, ok
}

// FromHeader extracts the token of an "Authorization: Bearer <token>" value; anything else is "".
func FromHeader(v string) string {
	scheme, tok, ok := strings.Cut(v, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(tok, " \t") {
		return ""
	}
	return tok
}
