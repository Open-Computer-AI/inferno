//go:build unit

package athenaconsole

import "testing"

func TestAddEnabledNeedsAConfiguredConsoleAndTheSwitch(t *testing.T) {
	t.Setenv("ATHENA_CONSOLE_RELAY_URL", "")
	t.Setenv("ATHENA_CONSOLE_RELAY_KEY_FILE", "")
	t.Setenv("ATHENA_CONSOLE_ACCOUNT_ADD", "1")
	if AddEnabled() {
		t.Fatal("not a console: must be off even with the switch")
	}
	t.Setenv("ATHENA_CONSOLE_RELAY_URL", "http://relay")
	t.Setenv("ATHENA_CONSOLE_RELAY_KEY_FILE", "/run/secrets/relay.key")
	t.Setenv("ATHENA_CONSOLE_ACCOUNT_ADD", "")
	if AddEnabled() {
		t.Fatal("switch unset: must be off")
	}
	t.Setenv("ATHENA_CONSOLE_ACCOUNT_ADD", "1")
	if !AddEnabled() {
		t.Fatal("configured console + switch: must be on")
	}
}
