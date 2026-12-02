package store_test

import (
	"context"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func TestSignedOutKindsAfterRestarts(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := context.Background()

	must := func(kind, step, reason string) {
		t.Helper()
		data := map[string]any{"kind": "claude", "crew": "yardmaster"}
		if step != "" {
			data["step"] = step
		}
		if reason != "" {
			data["reason"] = reason
		}
		if err := s.LogDispatch(ctx, "", kind, "yard", data); err != nil {
			t.Fatal(err)
		}
	}

	must("login_led", "logged_in", "")
	must("session_harness_error", "", store.ReasonNotLoggedIn)
	rows, err := s.SignedOutKinds(ctx, 500)
	if err != nil || len(rows) != 1 || rows[0].Kind != "claude" || rows[0].Crew != "yardmaster" {
		t.Fatalf("signed out after an error: %+v, %v", rows, err)
	}

	must("login_led", "logged_in_elsewhere", "")
	rows, err = s.SignedOutKinds(ctx, 500)
	if err != nil || len(rows) != 0 {
		t.Fatalf("signed out after outside login: %+v, %v", rows, err)
	}
}
