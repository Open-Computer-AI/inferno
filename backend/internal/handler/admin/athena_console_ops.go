package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// AthenaConsoleCapacity returns live voice capacity, paid/free account health, and US/India box fleet status.
func (h *AccountHandler) AthenaConsoleCapacity(c *gin.Context) {
	client := athenaConsoleClient()
	if client == nil {
		if athenaConsoleConfigured() {
			athenaConsoleError(c, errAthenaConsoleRelayDown)
			return
		}
		response.Error(c, http.StatusNotFound, "not an Athena console")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	out, err := client.Capacity(ctx)
	if err != nil {
		athenaConsoleError(c, err)
		return
	}
	response.Success(c, out)
}

// AthenaConsoleRefresh forces an immediate live usage poll on the token authority.
func (h *AccountHandler) AthenaConsoleRefresh(c *gin.Context) {
	client := athenaConsoleClient()
	if client == nil {
		if athenaConsoleConfigured() {
			athenaConsoleError(c, errAthenaConsoleRelayDown)
			return
		}
		response.Error(c, http.StatusNotFound, "not an Athena console")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	out, err := client.RefreshAccounts(ctx)
	if err != nil {
		athenaConsoleError(c, err)
		return
	}
	response.Success(c, out)
}

// AthenaConsoleResetBulk redeems banked resets on eligible low/rate-limited paid accounts.
// Uses WithoutCancel so closing the tab mid-request cannot lose a spend receipt.
func (h *AccountHandler) AthenaConsoleResetBulk(c *gin.Context) {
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
		Accounts         []any    `json:"accounts"`
		MaxWeeklyLeftPct *float64 `json:"max_weekly_left_pct"`
	}
	_ = c.ShouldBindJSON(&req)
	body := map[string]any{}
	if len(req.Accounts) > 0 {
		body["accounts"] = req.Accounts
	}
	if req.MaxWeeklyLeftPct != nil {
		body["max_weekly_left_pct"] = *req.MaxWeeklyLeftPct
	}
	spendCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 60*time.Second)
	defer cancel()
	out, err := client.ResetBulk(spendCtx, body)
	if err != nil {
		athenaConsoleError(c, err)
		return
	}
	response.Success(c, out)
}

// AthenaConsoleHealStale safely sleeps stale no-heartbeat Agent 37 boxes (live == 0).
func (h *AccountHandler) AthenaConsoleHealStale(c *gin.Context) {
	client := athenaConsoleClient()
	if client == nil {
		if athenaConsoleConfigured() {
			athenaConsoleError(c, errAthenaConsoleRelayDown)
			return
		}
		response.Error(c, http.StatusNotFound, "not an Athena console")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	out, err := client.HealStaleBoxes(ctx)
	if err != nil {
		athenaConsoleError(c, err)
		return
	}
	response.Success(c, out)
}
