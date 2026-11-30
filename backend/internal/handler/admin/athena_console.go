package admin

// OC-466 (Athena console): rows mirrored from the Athena token service (extra.athena_slot, no credentials) act through
// the console relay instead of this install's own sign-in. Everything else, and every row when the relay is not
// configured, keeps upstream's behaviour. See internal/pkg/athenaconsole.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/athenaconsole"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// athenaConsoleClient is the relay client (nil = not configured); a variable so tests can supply one.
var athenaConsoleClient = athenaconsole.FromEnv

// athenaConsoleRow returns the relay client and the token service's account index when this row is an Athena mirror.
func athenaConsoleRow(ctx context.Context, get func(context.Context, int64) (*service.Account, error), id int64) (*athenaconsole.Client, int, bool) {
	client := athenaConsoleClient()
	if client == nil || get == nil {
		return nil, 0, false
	}
	account, err := get(ctx, id)
	if err != nil || account == nil {
		return nil, 0, false
	}
	slot, ok := athenaconsole.Slot(account.Extra)
	if !ok {
		return nil, 0, false
	}
	return client, slot, true
}

// athenaConsoleUsage is the reset-credit view of one account, from the token service.
func athenaConsoleUsage(ctx context.Context, client *athenaconsole.Client, slot int) (*service.OpenAIQuotaUsage, error) {
	a, err := client.Account(ctx, slot)
	if err != nil {
		return nil, err
	}
	return &service.OpenAIQuotaUsage{
		Email:                 athenaconsole.String(a, "email"),
		PlanType:              athenaconsole.String(a, "plan"),
		RateLimitResetCredits: &service.OpenAIRateLimitResetCredits{AvailableCount: athenaconsole.Int(a, "weekly_resets")},
		FetchedAt:             time.Now().Unix(),
	}, nil
}

func athenaConsoleError(c *gin.Context, err error) {
	var se *athenaconsole.StatusError
	if errors.As(err, &se) {
		status := se.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		response.Error(c, status, se.Error())
		return
	}
	response.Error(c, http.StatusBadGateway, err.Error())
}

// athenaConsoleQuota answers the quota query for a mirrored row; false = not a mirror, run upstream's path.
func (h *OpenAIOAuthHandler) athenaConsoleQuota(c *gin.Context, accountID int64, refresh bool) bool {
	client, slot, ok := athenaConsoleRow(c.Request.Context(), h.adminGetAccount(), accountID)
	if !ok {
		return false
	}
	usage, err := athenaConsoleUsage(c.Request.Context(), client, slot)
	if err != nil {
		athenaConsoleError(c, err)
		return true
	}
	if refresh {
		response.Success(c, openAIQuotaRefreshResponse{OpenAIQuotaUsage: *usage, CachePersisted: true, CreditsCachePersisted: true})
	} else {
		response.Success(c, usage)
	}
	return true
}

// athenaConsoleReset redeems one banked reset on the token service for a mirrored row.
func (h *OpenAIOAuthHandler) athenaConsoleReset(c *gin.Context, accountID int64) bool {
	client, slot, ok := athenaConsoleRow(c.Request.Context(), h.adminGetAccount(), accountID)
	if !ok {
		return false
	}
	out, err := client.Reset(c.Request.Context(), slot)
	if err != nil {
		athenaConsoleError(c, err)
		return true
	}
	if !athenaconsole.ResetApplied(out) {
		response.Error(c, http.StatusConflict, fmt.Sprintf("reset not applied by the token service: %v", out["result"]))
		return true
	}
	resp := openAIQuotaResetResponse{
		OpenAIQuotaResetResult: service.OpenAIQuotaResetResult{Code: fmt.Sprint(out["result"]), WindowsReset: 1},
		AccountStateRecovered:  true,
	}
	if usage, err := athenaConsoleUsage(c.Request.Context(), client, slot); err == nil {
		resp.Quota, resp.CacheRefreshed = usage, true
	} else {
		resp.WarningCode = "reset_credit_cache_refresh_failed"
	}
	response.Success(c, resp)
	return true
}

func (h *OpenAIOAuthHandler) adminGetAccount() func(context.Context, int64) (*service.Account, error) {
	if h == nil || h.adminService == nil {
		return nil
	}
	return h.adminService.GetAccount
}

// athenaConsoleRotation pauses or resumes a mirrored row on the token service before the local flag changes.
// false = not a mirror (upstream's path); true with handled = an error answer was already written.
func (h *AccountHandler) athenaConsoleRotation(c *gin.Context, accountID int64, schedulable bool) (mirror, handled bool) {
	if h == nil || h.adminService == nil {
		return false, false
	}
	client, slot, ok := athenaConsoleRow(c.Request.Context(), h.adminService.GetAccount, accountID)
	if !ok {
		return false, false
	}
	if _, err := client.SetRotation(c.Request.Context(), slot, schedulable); err != nil {
		athenaConsoleError(c, err)
		return true, true
	}
	return true, false
}
