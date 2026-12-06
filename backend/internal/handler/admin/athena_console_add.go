package admin

// OC-482 item 2 (Athena console): add a voice account by device sign-in. The console only starts the token service's own
// add flow (account_tool.py add, through the console relay) and shows its link and one-time code; the sign-in lands in
// the token service's account folder, never in this install. Not configured as an Athena console = 404.

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

var athenaAddName = regexp.MustCompile(`^a\d{1,3}$`)

// athenaAddOn is the switch ATHENA_CONSOLE_ACCOUNT_ADD=1; off = both routes answer 404, as before this change.
var athenaAddOn = func() bool { return os.Getenv("ATHENA_CONSOLE_ACCOUNT_ADD") == "1" }

// athenaReauthOn is the switch ATHENA_CONSOLE_ACCOUNT_REAUTH=1 (OC-625); off = {"reauth": true} answers 404.
var athenaReauthOn = func() bool { return os.Getenv("ATHENA_CONSOLE_ACCOUNT_REAUTH") == "1" }

// athenaAddFields are the only fields of the relay's answer that reach the browser.
var athenaAddFields = []string{"name", "state", "age_s", "verification_url", "user_code", "mode"}

func athenaAddView(out map[string]any) map[string]any {
	view := make(map[string]any, len(athenaAddFields))
	for _, k := range athenaAddFields {
		if v, ok := out[k]; ok {
			view[k] = v
		}
	}
	return view
}

// AthenaConsoleAddStart starts a device sign-in for account `name` (e.g. "a10") on the token service.
func (h *AccountHandler) AthenaConsoleAddStart(c *gin.Context) {
	if !athenaAddOn() {
		response.Error(c, http.StatusNotFound, "not found")
		return
	}
	client := athenaConsoleClient()
	if client == nil {
		if athenaConsoleConfigured() {
			athenaConsoleError(c, errAthenaConsoleRelayDown)
			return
		}
		response.Error(c, http.StatusNotFound, "not an Athena console")
		return
	}
	var req struct {
		Name   string `json:"name"`
		Reauth bool   `json:"reauth"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !athenaAddName.MatchString(req.Name) {
		response.Error(c, http.StatusBadRequest, "name must look like a10")
		return
	}
	if req.Reauth && !athenaReauthOn() { // OC-625 off: a re-authorize request is not a route here
		response.Error(c, http.StatusNotFound, "not found")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	start := client.StartAdd
	if req.Reauth {
		start = client.StartReauth
	}
	out, err := start(ctx, req.Name)
	if err != nil {
		athenaConsoleError(c, err)
		return
	}
	response.Success(c, athenaAddView(out))
}

// AthenaConsoleAddStatus reports the add for `name`: starting, waiting_for_sign_in (+ link and code), added, expired, failed.
func (h *AccountHandler) AthenaConsoleAddStatus(c *gin.Context) {
	if !athenaAddOn() {
		response.Error(c, http.StatusNotFound, "not found")
		return
	}
	client := athenaConsoleClient()
	if client == nil {
		if athenaConsoleConfigured() {
			athenaConsoleError(c, errAthenaConsoleRelayDown)
			return
		}
		response.Error(c, http.StatusNotFound, "not an Athena console")
		return
	}
	name := c.Param("name")
	if !athenaAddName.MatchString(name) {
		response.Error(c, http.StatusBadRequest, "name must look like a10")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	out, err := client.AddStatus(ctx, name)
	if err != nil {
		athenaConsoleError(c, err)
		return
	}
	response.Success(c, athenaAddView(out))
}
