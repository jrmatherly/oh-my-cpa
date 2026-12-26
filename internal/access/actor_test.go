package access

import (
	"context"
	"testing"
)

func TestActorTravelsInTheContext(t *testing.T) {
	if actor, ok := ActorFrom(context.Background()); ok || actor != (Actor{}) {
		t.Fatalf("context without an actor: %+v %v", actor, ok)
	}
	want := Actor{Kind: KindPerson, ID: "p-1", Role: RoleAuditor, Name: "Ana"}
	ctx := WithActor(context.Background(), want)
	if actor, ok := ActorFrom(ctx); !ok || actor != want {
		t.Fatalf("round trip: %+v %v", actor, ok)
	}
	if actor, ok := ActorFrom(WithActor(ctx, Actor{})); !ok || actor != (Actor{}) {
		t.Fatalf("nobody signed in: %+v %v", actor, ok)
	}
}
