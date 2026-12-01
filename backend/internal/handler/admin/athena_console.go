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

// athenaConsoleClient is the relay client (nil = not configured or its key is unreadable); athenaConsoleConfigured says
// whether this install is an Athena console at all. Variables so tests can supply them.
var (
	athenaConsoleClient     = athenaconsole.FromEnv
	athenaConsoleConfigured = athenaconsole.Configured
)

// errAthenaConsoleRelayDown: a configured console whose relay client cannot be built yet. A mirror row then fails
// instead of falling back to this install's own sign-in (it holds none for these accounts).
var errAthenaConsoleRelayDown = errors.New("Athena console relay is not available (key file unreadable); nothing was changed")

// athenaConsoleRow says whether this row is an Athena mirror and, if so, returns the relay client and the token
// service's account index. mirror=false: upstream's path. err!=nil: answer with the error (mirror or lookup unknown).
func athenaConsoleRow(ctx context.Context, get func(context.Context, int64) (*service.Account, error), id int64) (client *athenaconsole.Client, slot int, mirror bool, err error) {
	client = athenaConsoleClient()
	if (client == nil && !athenaConsoleConfigured()) || get == nil {
		return nil, 0, false, nil
	}
	account, getErr := get(ctx, id)
	if getErr != nil || account == nil {
		if client == nil { // not a working console: let upstream's path report its own lookup error
			return nil, 0, false, nil
		}
		if getErr == nil {
			getErr = fmt.Errorf("account %d not found", id)
		}
		return nil, 0, false, getErr
	}
	slot, ok := athenaconsole.Slot(account.Extra)
	if !ok {
		return nil, 0, false, nil
	}
	if client == nil {
		return nil, slot, true, errAthenaConsoleRelayDown
	}
	return client, slot, true, nil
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

// athenaConsoleError answers a relay failure. The relay's own 401/403 (a wrong or rotated console key) becomes 502: the
// admin UI reads 401 as "this admin session expired" and would log the operator out.
func athenaConsoleError(c *gin.Context, err error) {
	var se *athenaconsole.StatusError
	if errors.As(err, &se) {
		status := se.Status
		if status < 400 || status > 599 || status == http.StatusUnauthorized || status == http.StatusForbidden ||
			status == http.StatusProxyAuthRequired {
			status = http.StatusBadGateway
		}
		response.Error(c, status, se.Error())
		return
	}
	if errors.Is(err, errAthenaConsoleRelayDown) {
		response.Error(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	response.Error(c, http.StatusBadGateway, err.Error())
}

// athenaConsoleMirrorUsage reads a mirrored row's usage from the token service. mirror=false: not a mirror, run
// upstream's path. ok=false: an error answer was already written.
func (h *OpenAIOAuthHandler) athenaConsoleMirrorUsage(c *gin.Context, accountID int64) (usage *service.OpenAIQuotaUsage, mirror, ok bool) {
	client, slot, mirror, err := athenaConsoleRow(c.Request.Context(), h.adminGetAccount(), accountID)
	if err != nil {
		athenaConsoleError(c, err)
		return nil, true, false
	}
	if !mirror {
		return nil, false, false
	}
	usage, err = athenaConsoleUsage(c.Request.Context(), client, slot)
	if err != nil {
		athenaConsoleError(c, err)
		return nil, true, false
	}
	return usage, true, true
}

// athenaConsoleRefreshResponse persists the reset-credit snapshot like upstream's refresh (the snapshot is the account
// row's own extra field; no sign-in is used) and reports what was saved.
func (h *OpenAIOAuthHandler) athenaConsoleRefreshResponse(c *gin.Context, accountID int64, usage *service.OpenAIQuotaUsage) openAIQuotaRefreshResponse {
	out := openAIQuotaRefreshResponse{OpenAIQuotaUsage: *usage}
	if h.quotaService != nil {
		out.CreditsCachePersisted = h.quotaService.CacheCreditsSnapshot(c.Request.Context(), accountID, usage) == nil
		out.CachePersisted = h.quotaService.CacheResetCreditsSnapshot(c.Request.Context(), accountID, usage.RateLimitResetCredits) == nil
	}
	return out
}

// athenaConsoleQuota answers the quota query for a mirrored row; false = not a mirror, run upstream's path.
func (h *OpenAIOAuthHandler) athenaConsoleQuota(c *gin.Context, accountID int64, refresh bool) bool {
	usage, mirror, ok := h.athenaConsoleMirrorUsage(c, accountID)
	if !mirror {
		return false
	}
	if !ok {
		return true
	}
	if refresh {
		response.Success(c, h.athenaConsoleRefreshResponse(c, accountID, usage))
	} else {
		response.Success(c, usage)
	}
	return true
}

// athenaConsoleReset redeems one banked reset on the token service for a mirrored row, then clears this install's own
// error / rate-limit state for the row the way upstream's post-process does (without token invalidation: the row holds
// no sign-in).
func (h *OpenAIOAuthHandler) athenaConsoleReset(c *gin.Context, accountID int64) bool {
	client, slot, mirror, err := athenaConsoleRow(c.Request.Context(), h.adminGetAccount(), accountID)
	if err != nil {
		athenaConsoleError(c, err)
		return true
	}
	if !mirror {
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
	}
	if h.rateLimitService != nil {
		if _, recErr := h.rateLimitService.RecoverAccountState(c.Request.Context(), accountID, service.AccountRecoveryOptions{}); recErr == nil {
			resp.AccountStateRecovered = true
		}
	}
	if !resp.AccountStateRecovered {
		resp.WarningCode = service.OpenAIQuotaResetWarningAccountRecoveryFailed
	}
	if usage, err := athenaConsoleUsage(c.Request.Context(), client, slot); err == nil {
		resp.Quota, resp.CacheRefreshed = usage, true
	} else if resp.WarningCode == "" {
		resp.WarningCode = service.OpenAIQuotaResetWarningCacheRefreshFailed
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
	client, slot, mirror, err := athenaConsoleRow(c.Request.Context(), h.adminService.GetAccount, accountID)
	if err != nil {
		athenaConsoleError(c, err)
		return true, true
	}
	if !mirror {
		return false, false
	}
	if _, err := client.SetRotation(c.Request.Context(), slot, schedulable); err != nil {
		athenaConsoleError(c, err)
		return true, true
	}
	return true, false
}

// athenaConsoleBulkSchedulable refuses a bulk Pause/Resume that would touch a mirrored row: the token service keeps its
// own rotation, so flipping only the local flag would leave the two disagreeing. Filters (an unknown row set) are refused
// on a console install. true = an error answer was written.
func (h *AccountHandler) athenaConsoleBulkSchedulable(c *gin.Context, ids []int64, filtered bool) bool {
	if h == nil || h.adminService == nil || (athenaConsoleClient() == nil && !athenaConsoleConfigured()) {
		return false
	}
	if filtered {
		response.Error(c, http.StatusConflict, "Pause/Resume by filter is off on the Athena console: select the rows, or use each row's own button")
		return true
	}
	for _, id := range ids {
		_, _, mirror, err := athenaConsoleRow(c.Request.Context(), h.adminService.GetAccount, id)
		if err != nil && !mirror {
			athenaConsoleError(c, err)
			return true
		}
		if mirror {
			response.Error(c, http.StatusConflict, fmt.Sprintf("account %d is an Athena token-service account: pause or resume it with its own button", id))
			return true
		}
	}
	return false
}
