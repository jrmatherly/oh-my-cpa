// Package access names who is behind a piece of work.
package access

import "context"

type Role string

const (
	RoleAdmin    Role = "admin"
	RoleOperator Role = "operator"
	RoleAuditor  Role = "auditor"
	RoleUser     Role = "user"
)

type Kind string

const (
	KindPerson        Kind = "person"
	KindManagementKey Kind = "management-key"
	KindSystem        Kind = "system"
)

// Actor is who an audit event names. The zero Actor means nobody has signed in.
type Actor struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id,omitempty"`
	Role Role   `json:"role,omitempty"`
	Name string `json:"name,omitempty"`
}

var (
	// ManagementKey is a shared key, so it names no person.
	ManagementKey = Actor{Kind: KindManagementKey, Role: RoleAdmin}
	// System is the console acting by itself, or work with no request behind it.
	System = Actor{Kind: KindSystem}
)

type actorKey struct{}

func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFrom returns System for a context that never passed through a request, and the zero
// Actor for a request without a sign-in.
func ActorFrom(ctx context.Context) Actor {
	if actor, ok := ctx.Value(actorKey{}).(Actor); ok {
		return actor
	}
	return System
}
