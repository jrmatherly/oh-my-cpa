package access

import (
	"context"
	"testing"
)

func TestActorTravelsInTheContext(t *testing.T) {
	if actor := ActorFrom(context.Background()); actor != System {
		t.Fatalf("context without a request: %+v", actor)
	}
	want := Actor{Kind: KindPerson, ID: "p-1", Role: RoleAuditor, Name: "Ana"}
	ctx := WithActor(context.Background(), want)
	if actor := ActorFrom(ctx); actor != want {
		t.Fatalf("round trip: %+v", actor)
	}
	if actor := ActorFrom(WithActor(ctx, Actor{})); actor != (Actor{}) {
		t.Fatalf("nobody signed in: %+v", actor)
	}
}
