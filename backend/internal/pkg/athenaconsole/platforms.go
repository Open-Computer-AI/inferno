package athenaconsole

import (
	"os"
	"strings"
)

// VisiblePlatforms is the list of platforms the admin console offers (OC-482 item 4, owner 12-01: keep GPT and Grok,
// hide the rest; nothing is deleted). From ATHENA_CONSOLE_PLATFORMS ("openai,grok"); unset = nil = every platform, so
// the public settings JSON is byte-identical to upstream. Only what the frontend lists is filtered: existing rows of a
// hidden platform keep their name, colour and actions.
func VisiblePlatforms() []string {
	return VisiblePlatformsFrom(os.Getenv("ATHENA_CONSOLE_PLATFORMS"))
}

// VisiblePlatformsFrom parses a comma list (lowercased, trimmed, de-duplicated, order kept); empty = nil.
func VisiblePlatformsFrom(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}
