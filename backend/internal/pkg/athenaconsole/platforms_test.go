//go:build unit

package athenaconsole

import (
	"encoding/json"
	"reflect"
	"testing"
)

// OC-482 (owner 12-01: "leave Grok and leave ChatGPT. Everything else, just get rid of it"; asked: hide, behind a
// switch, delete nothing): ATHENA_CONSOLE_PLATFORMS lists the platforms the console offers. Unset = every platform.
func TestVisiblePlatforms(t *testing.T) {
	t.Setenv("ATHENA_CONSOLE_PLATFORMS", "")
	if got := VisiblePlatforms(); got != nil {
		t.Fatalf("unset must mean every platform (nil), got %v", got)
	}
	t.Setenv("ATHENA_CONSOLE_PLATFORMS", " OpenAI, grok ,openai,, ")
	if got := VisiblePlatforms(); !reflect.DeepEqual(got, []string{"openai", "grok"}) {
		t.Fatalf("got %v", got)
	}
}

// Off must leave the public settings JSON byte-identical: the field is omitted when nil.
func TestVisiblePlatformsOmittedWhenOff(t *testing.T) {
	type payload struct {
		A                      bool     `json:"a"`
		AthenaConsolePlatforms []string `json:"athena_console_platforms,omitempty"`
	}
	raw, _ := json.Marshal(payload{A: true, AthenaConsolePlatforms: VisiblePlatformsFrom("")})
	if string(raw) != `{"a":true}` {
		t.Fatalf("off changed the JSON: %s", raw)
	}
}
