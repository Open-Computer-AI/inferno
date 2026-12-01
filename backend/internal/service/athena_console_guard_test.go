//go:build unit

package service

import (
	"encoding/json"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

func TestScopedAthenaMirrorGuard(t *testing.T) {
	mirror := &Account{ID: 7, Extra: map[string]any{"athena_slot": "a3"}}
	plain := &Account{ID: 8}
	pause := map[string]json.RawMessage{"schedulable": json.RawMessage("false")}
	rename := map[string]json.RawMessage{"name": json.RawMessage(`"x"`)}

	t.Setenv("ATHENA_CONSOLE_RELAY_URL", "")
	if scopedAthenaMirrorGuard(pause, mirror) != nil {
		t.Fatal("an install without the console relay must be unchanged")
	}
	t.Setenv("ATHENA_CONSOLE_RELAY_URL", "http://relay.test")
	t.Setenv("ATHENA_CONSOLE_RELAY_KEY_FILE", "/nonexistent")
	if err := scopedAthenaMirrorGuard(pause, mirror); infraerrors.Code(err) != 403 {
		t.Fatalf("scoped pause of a mirror row on a console: want 403, got %v", err)
	}
	if scopedAthenaMirrorGuard(rename, mirror) != nil || scopedAthenaMirrorGuard(pause, plain) != nil {
		t.Fatal("only a schedulable change on a mirror row is refused")
	}
}
