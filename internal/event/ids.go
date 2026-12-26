package event

import (
	"strings"

	"github.com/google/uuid"
)

// Internal IDs are derived, so that the same thing seen twice, by two channels or
// after a replay, always has the same ID.
var namespace = uuid.MustParse("6f0f6a1c-6d0b-5a57-9a86-3f1f0f4f8b11")

const sep = "\x1f"

func derive(parts ...string) uuid.UUID {
	return uuid.NewSHA1(namespace, []byte(strings.Join(parts, sep)))
}

// SessionID identifies a provider session on one machine.
func SessionID(provider string, machine uuid.UUID, external string) uuid.UUID {
	return derive("session", provider, machine.String(), external)
}

// AgentID identifies an agent in a session. An empty external ID is the main agent.
func AgentID(session uuid.UUID, external string) uuid.UUID {
	return derive("agent", session.String(), external)
}

func ToolCallID(session uuid.UUID, external string) uuid.UUID {
	return derive("tool", session.String(), external)
}

// ProviderTaskID identifies an entry of the provider's own task list.
func ProviderTaskID(session uuid.UUID, external string) uuid.UUID {
	return derive("provider-task", session.String(), external)
}

// SessionTaskID identifies the inferred task that represents an external session.
func SessionTaskID(session uuid.UUID) uuid.UUID {
	return derive("session-task", session.String())
}

// ID derives an event ID from the scope (normally the session) and a natural key
// that says what happened, for example "tool:abc:end".
func ID(scope uuid.UUID, naturalKey string) uuid.UUID {
	return derive("event", scope.String(), naturalKey)
}

// Ptr returns a pointer to a copy of id.
func Ptr(id uuid.UUID) *uuid.UUID { return &id }
