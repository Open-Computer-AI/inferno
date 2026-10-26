package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	coderws "github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const (
	defaultLiveMaxSessionDuration = time.Hour
	liveLeaseRefreshInterval      = 20 * time.Second
	liveRedisOperationTimeout     = 3 * time.Second
	liveClosedRecordTTL           = 24 * time.Hour
	liveObserverPollInterval      = 250 * time.Millisecond
	liveObserverStoreRetryLimit   = 5
	liveUpstreamBodyLimit         = 2 << 20
)

// liveObserverStoreRetryInterval 是 var 以便测试缩短 store 报错的重试等待。
var liveObserverStoreRetryInterval = time.Second

var liveReservationRefreshInterval = 20 * time.Second

// liveProxyOwnerCheckInterval is how often a proxy checks the store for a newer owner; atomic so tests can
// shorten it while proxies from earlier tests are still running.
var liveProxyOwnerCheckInterval = func() *atomic.Int64 {
	interval := new(atomic.Int64)
	interval.Store(int64(liveLeaseRefreshInterval))
	return interval
}()

var (
	chatGPTLiveCallsURL = "https://chatgpt.com/backend-api/codex/realtime/calls?intent=quicksilver&architecture=avas"
	// The Live SDP offer is created through ChatGPT's Codex endpoint, but the
	// authenticated server-side sideband is served by the OpenAI Live endpoint.
	// Keeping these origins separate is required: the former accepts the call
	// creation POST, while the latter owns the WebSocket for {call_id}.
	openAILiveSidebandBaseURL = "wss://api.openai.com/v1/live"
)

const liveAdmissionRecoveryAttempts = 1

type liveFrameConn interface {
	ReadFrame(ctx context.Context) (coderws.MessageType, []byte, error)
	WriteFrame(ctx context.Context, msgType coderws.MessageType, payload []byte) error
	Close() error
}

func liveSidebandReadError(err error) error {
	if coderws.CloseStatus(err) == coderws.StatusNormalClosure {
		return ErrLiveCallNotFound
	}
	return err
}

func hashLiveCallID(callID string) string {
	sum := sha256.Sum256([]byte(callID))
	return hex.EncodeToString(sum[:])
}

func liveGroupID(groupID *int64) int64 {
	if groupID == nil {
		return 0
	}
	return *groupID
}

func liveOptionalID(value int64) *int64 {
	if value <= 0 {
		return nil
	}
	result := value
	return &result
}

func (s *OpenAIGatewayService) liveStore() (LiveCallStore, error) {
	if s == nil || s.cache == nil {
		return nil, ErrLiveUnavailable
	}
	store, ok := s.cache.(LiveCallStore)
	if !ok {
		return nil, ErrLiveUnavailable
	}
	return store, nil
}

func (s *OpenAIGatewayService) liveConcurrencyCache() (LiveConcurrencyCache, error) {
	if s == nil || s.concurrencyService == nil || s.concurrencyService.cache == nil {
		return nil, ErrLiveUnavailable
	}
	cache, ok := s.concurrencyService.cache.(LiveConcurrencyCache)
	if !ok {
		return nil, ErrLiveUnavailable
	}
	return cache, nil
}

func (s *OpenAIGatewayService) liveMaxSessionDuration() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.Gateway.Live.MaxSessionDurationSeconds > 0 {
		return time.Duration(s.cfg.Gateway.Live.MaxSessionDurationSeconds) * time.Second
	}
	return defaultLiveMaxSessionDuration
}

func ValidateLiveCallRequest(request *LiveCallRequest) error {
	if request == nil || strings.TrimSpace(request.SDP) == "" {
		return errors.New("sdp is required")
	}
	if len(request.Session) == 0 || !json.Valid(request.Session) {
		return errors.New("session must be valid JSON")
	}
	var sessionObject map[string]json.RawMessage
	if err := json.Unmarshal(request.Session, &sessionObject); err != nil {
		return errors.New("session must be a JSON object")
	}
	if sessionObject == nil {
		return errors.New("session must be a JSON object")
	}
	return nil
}

// reloadLiveAdmissionState rereads both policy owners after Redis reports a
// stale or missing authority. The publication is deliberately part of the
// recovery attempt: admission cannot proceed on a DB snapshot that has not
// been acknowledged by the Redis fence.
func (s *OpenAIGatewayService) reloadLiveAdmissionState(
	ctx context.Context,
	accountID int64,
	userID int64,
) (*Account, ConcurrencyPolicy, int64, error) {
	if s == nil || s.accountRepo == nil || s.userRepo == nil || s.concurrencyService == nil {
		return nil, ConcurrencyPolicy{}, 0, ErrConcurrencyPolicyAdmissionUnavailable
	}
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return nil, ConcurrencyPolicy{}, 0, fmt.Errorf("reload Live account policy: %w", err)
	}
	if account == nil || account.ID != accountID {
		return nil, ConcurrencyPolicy{}, 0, fmt.Errorf("reload Live account policy: account %d not found", accountID)
	}
	user, err := s.userRepo.GetByID(ctx, userID)
	if err != nil {
		return nil, ConcurrencyPolicy{}, 0, fmt.Errorf("reload Live user policy: %w", err)
	}
	if user == nil || user.ID != userID {
		return nil, ConcurrencyPolicy{}, 0, fmt.Errorf("reload Live user policy: user %d not found", userID)
	}
	publisher, ok := s.concurrencyService.cache.(ConcurrencyPolicyPublisher)
	if !ok || publisher == nil {
		return nil, ConcurrencyPolicy{}, 0, ErrConcurrencyPolicyAdmissionUnavailable
	}
	accountPolicy := concurrencyPolicyForAccount(account)
	userPolicy := concurrencyPolicyForUser(user)
	if err := publisher.PublishAccountConcurrencyPolicy(ctx, account.ID, accountPolicy, account.ConcurrencyPolicyGeneration); err != nil {
		return nil, ConcurrencyPolicy{}, 0, fmt.Errorf("republish Live account policy: %w", err)
	}
	if err := publisher.PublishUserConcurrencyPolicy(ctx, user.ID, userPolicy, user.ConcurrencyPolicyGeneration); err != nil {
		return nil, ConcurrencyPolicy{}, 0, fmt.Errorf("republish Live user policy: %w", err)
	}
	return account, userPolicy, user.ConcurrencyPolicyGeneration, nil
}

// CreateLiveCall creates a Frameless session under one typed account+user Live
// reservation. Ordinary request slots are not acquired on this path.
func (s *OpenAIGatewayService) CreateLiveCall(
	ctx context.Context,
	request *LiveCallRequest,
	identity LiveCallIdentity,
	userPolicy ConcurrencyPolicy,
	userPolicyGeneration int64,
) (*LiveCallCreated, error) {
	if err := ValidateLiveCallRequest(request); err != nil {
		return nil, err
	}
	if s == nil || s.concurrencyService == nil {
		return nil, ErrConcurrencyPolicyAdmissionUnavailable
	}
	createStarted := time.Now()
	store, err := s.liveStore()
	if err != nil {
		return nil, err
	}
	attestationStarted := time.Now()
	attestation, attestationCiphertext, err := s.prepareLiveAttestation(ctx)
	if err != nil {
		return nil, err
	}
	attestationMs := time.Since(attestationStarted).Milliseconds()

	excluded := make(map[int64]struct{})
	// Live 按通话时长计费，不属于 token 利润门的语义范围：显式豁免，避免
	// 防御性装门按文本 D 过滤 Live 账号池且门与计费时刻不同源。
	ctx = WithOpenAIProfitControlSuppressed(ctx)
	model := strings.TrimSpace(gjson.GetBytes(request.Session, "model").String())
	if model == "" {
		model = "gpt-live"
	}
	var lastErr error
	for attempt := 0; attempt <= 3; attempt++ {
		selectStarted := time.Now()
		selection, _, selectErr := s.SelectAccountWithSchedulerForLive(
			ctx,
			identity.GroupID,
			"",
			uuid.NewString(),
			"",
			excluded,
			OpenAIUpstreamTransportHTTPSSE,
			OpenAIEndpointCapabilityLive,
			false,
			false,
			false,
		)
		if selectErr != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, selectErr
		}
		if selection == nil || selection.Account == nil || !selection.Acquired {
			if selection != nil && selection.ReleaseFunc != nil {
				selection.ReleaseFunc()
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, ErrLiveConcurrencyFull
		}

		account := selection.Account
		selectionRelease := selection.ReleaseFunc
		if selectionRelease == nil {
			selectionRelease = func() {}
		}
		var (
			leaseID     string
			admission   ConcurrencyAdmissionResult
			reservation *LiveReservation
			acquireErr  error
		)
		for admissionAttempt := 0; admissionAttempt <= liveAdmissionRecoveryAttempts; admissionAttempt++ {
			leaseID = generateRequestID()
			admissionRequest := ConcurrencyAdmissionRequest{
				AccountID:         account.ID,
				AccountPolicy:     concurrencyPolicyForAccount(account),
				AccountGeneration: account.ConcurrencyPolicyGeneration,
				UserID:            identity.UserID,
				UserPolicy:        userPolicy,
				UserGeneration:    userPolicyGeneration,
				APIKeyID:          identity.APIKeyID,
				Class:             ConcurrencyClassLive,
				ReservationID:     leaseID,
			}
			admission, reservation, acquireErr = s.concurrencyService.AcquireLiveReservation(ctx, admissionRequest)
			if acquireErr == nil && admission.Acquired {
				break
			}
			if admissionAttempt == liveAdmissionRecoveryAttempts ||
				(!errors.Is(acquireErr, ErrConcurrencyPolicyAdmissionStale) && !errors.Is(acquireErr, ErrConcurrencyPolicyAdmissionUnavailable)) {
				break
			}
			refreshedAccount, refreshedUserPolicy, refreshedUserGeneration, reloadErr := s.reloadLiveAdmissionState(ctx, account.ID, identity.UserID)
			if reloadErr != nil {
				selectionRelease()
				return nil, reloadErr
			}
			account = refreshedAccount
			userPolicy = refreshedUserPolicy
			userPolicyGeneration = refreshedUserGeneration
		}
		if acquireErr != nil || !admission.Acquired {
			selectionRelease()
			if acquireErr != nil {
				return nil, acquireErr
			}
			if admission.DeniedScope == "account" {
				excluded[account.ID] = struct{}{}
				lastErr = &ConcurrencyCapacityError{
					Class:  ConcurrencyClassLive,
					Scope:  admission.DeniedScope,
					Reason: "capacity_exhausted",
				}
				continue
			}
			return nil, &ConcurrencyCapacityError{
				Class:  ConcurrencyClassLive,
				Scope:  admission.DeniedScope,
				Reason: "capacity_exhausted",
			}
		}
		reservation.StartRefresh(ctx)

		selectMs := time.Since(selectStarted).Milliseconds()
		upstreamStarted := time.Now()
		created, createErr := s.createUpstreamLiveCall(reservation.Context(), account, request, attestation)
		upstreamMs := time.Since(upstreamStarted).Milliseconds()
		selectionRelease()
		if reservation.Lost() {
			if created != nil {
				s.cleanupCreatedLiveCall(account, created)
			}
			_ = reservation.Release(context.Background())
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrLiveUnavailable
		}
		if createErr != nil {
			if created != nil {
				s.cleanupCreatedLiveCall(account, created)
			}
			_ = reservation.Release(context.Background())
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Live creation uses the same account scheduler as the other OpenAI
			// paths, so apply the established health/rate-limit policy here too.
			// Without this call a Live 429/403 only entered the request-local
			// failover loop and the same unhealthy account was eligible again on
			// the next call.
			if upstreamErr, ok := createErr.(*UpstreamFailoverError); ok {
				if account.Platform == PlatformOpenAI &&
					(upstreamErr.StatusCode == http.StatusUnauthorized || upstreamErr.StatusCode == http.StatusForbidden) {
					// Live sideband/account auth failures are terminal for this
					// account even when Cloudflare returns plain text instead of a
					// structured OpenAI error body. Park it before the next call;
					// persist the short quarantine so another API worker does not
					// immediately select the same account from the scheduler cache.
					s.BlockAccountScheduling(account, time.Time{}, "openai_live_access")
					if s.accountRepo != nil {
						stateCtx, cancel := openAIAccountStateContext(ctx)
						_ = s.accountRepo.SetTempUnschedulable(
							stateCtx,
							account.ID,
							time.Now().Add(10*time.Minute),
							"openai_live_access",
						)
						cancel()
					}
				}
				s.handleOpenAIAccountUpstreamError(
					ctx,
					account,
					upstreamErr.StatusCode,
					upstreamErr.ResponseHeaders,
					upstreamErr.ResponseBody,
					model,
				)
			}
			if !s.shouldFailoverLiveCreateError(createErr) {
				return nil, createErr
			}
			excluded[account.ID] = struct{}{}
			lastErr = createErr
			continue
		}
		if err := ctx.Err(); err != nil {
			s.cleanupCreatedLiveCall(account, created)
			_ = reservation.Release(context.Background())
			return nil, err
		}

		now := time.Now()
		record := &LiveCallRecord{
			CallID:                created.CallID,
			CallHash:              hashLiveCallID(created.CallID),
			AccountID:             account.ID,
			APIKeyID:              identity.APIKeyID,
			UserID:                identity.UserID,
			GroupID:               liveGroupID(identity.GroupID),
			SubscriptionID:        liveGroupID(identity.SubscriptionID),
			LeaseID:               leaseID,
			Model:                 model,
			CreatedAt:             now,
			ExpiresAt:             now.Add(s.liveMaxSessionDuration()),
			Controller:            LiveControllerPending,
			UserAgent:             identity.UserAgent,
			IPAddress:             identity.IPAddress,
			InboundEndpoint:       identity.InboundEndpoint,
			AttestationCiphertext: attestationCiphertext,
			UpstreamSessionID:     created.UpstreamSessionID,
			UpstreamThreadID:      created.UpstreamThreadID,
		}
		if transferErr := reservation.TransferToCall(record); transferErr != nil {
			s.cleanupCreatedLiveCall(account, created)
			_ = reservation.Release(context.Background())
			return nil, fmt.Errorf("transfer live reservation: %w", transferErr)
		}
		mappingTTL := s.liveMaxSessionDuration() + 5*time.Minute
		if saveErr := store.SaveLiveCall(ctx, record, mappingTTL); saveErr != nil {
			s.cleanupCreatedLiveCall(account, created)
			_ = reservation.Release(context.Background())
			return nil, fmt.Errorf("save live call mapping: %w", saveErr)
		}
		created.Account = account
		go s.observeLiveCall(record)
		// One line per call shows where a slow first call went: attestation,
		// account selection, token/headers or the upstream request itself.
		logger.FromContext(ctx).Info(
			"OpenAI Live create timing",
			zap.Int64("account_id", account.ID),
			zap.Int("attempt", attempt),
			zap.Int64("attestation_ms", attestationMs),
			zap.Int64("select_ms", selectMs),
			zap.Int64("upstream_ms", upstreamMs),
			zap.Int64("total_ms", time.Since(createStarted).Milliseconds()),
		)
		return created, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrLiveUnavailable
}

// cleanupCreatedLiveCall is best-effort compensation for a successful
// upstream POST whose local Live record could not be persisted. It uses a
// fresh bounded context because the inbound request may already be canceled;
// only upstream Locations on the known ChatGPT origin are accepted.
func (s *OpenAIGatewayService) cleanupCreatedLiveCall(account *Account, created *LiveCallCreated) {
	if s == nil || account == nil || created == nil || strings.TrimSpace(created.Location) == "" || s.httpUpstream == nil {
		return
	}
	base, err := url.Parse(chatGPTLiveCallsURL)
	if err != nil {
		return
	}
	target, err := url.Parse(strings.TrimSpace(created.Location))
	if err != nil {
		return
	}
	if !target.IsAbs() {
		target = base.ResolveReference(target)
	}
	if target.Scheme != base.Scheme || target.Host != base.Host {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
	defer cancel()
	token, _, err := s.GetAccessToken(cleanupCtx, account)
	if err != nil {
		return
	}
	request, err := http.NewRequestWithContext(cleanupCtx, http.MethodDelete, target.String(), nil)
	if err != nil {
		return
	}
	authHeaders, err := s.buildOpenAIAuthenticationHeaders(cleanupCtx, account, token)
	if err != nil {
		return
	}
	for key, values := range authHeaders {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	request.Host = base.Host
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(cleanupCtx, s.accountRepo, request.Header, account); err != nil {
		return
	}
	response, err := s.doOpenAIUpstream(request, resolveAccountProxyURL(account), account)
	if err == nil && response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		logger.FromContext(cleanupCtx).Warn("OpenAI Live upstream cleanup failed", zap.Int64("account_id", account.ID), zap.String("call_id", created.CallID), zap.Error(err))
	}
}

func (s *OpenAIGatewayService) shouldFailoverLiveCreateError(err error) bool {
	var upstreamErr *UpstreamFailoverError
	if !errors.As(err, &upstreamErr) {
		// 凭证读取和网络传输错误都可能只影响当前账号或代理。
		return true
	}
	// Merge note (integrate/stage-all-20261025): upstream added an account
	// parameter that enables a model_not_found 400 failover. Live creation
	// keeps stage's failover policy, so no account is passed here and that
	// branch never applies (pinned by TestLiveCreateFailoverKeepsStagePolicy).
	return s.shouldFailoverOpenAIUpstreamResponse(
		nil,
		upstreamErr.StatusCode,
		"",
		upstreamErr.ResponseBody,
	)
}

func (s *OpenAIGatewayService) createUpstreamLiveCall(
	ctx context.Context,
	account *Account,
	request *LiveCallRequest,
	attestation string,
) (*LiveCallCreated, error) {
	prepareStarted := time.Now()
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "access_token", err)
		return nil, err
	}
	body, err := json.Marshal(struct {
		SDP     string          `json:"sdp"`
		Session json.RawMessage `json:"session"`
	}{
		SDP:     request.SDP,
		Session: request.Session,
	})
	if err != nil {
		return nil, err
	}
	reqCtx := WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI))
	upstreamReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, chatGPTLiveCallsURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	authHeaders, err := s.buildOpenAIAuthenticationHeaders(ctx, account, token)
	if err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "authentication_headers", err)
		return nil, err
	}
	for key, values := range authHeaders {
		for _, value := range values {
			upstreamReq.Header.Add(key, value)
		}
	}
	upstreamReq.Host = "chatgpt.com"
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, upstreamReq.Header, account); err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "account_headers", err)
		return nil, err
	}
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Accept", "application/sdp")
	upstreamReq.Header.Set(liveAttestationHeader, attestation)
	upstreamSessionID, upstreamThreadID := applyLiveUpstreamIdentityHeaders(upstreamReq.Header, "", "")
	prepareMs := time.Since(prepareStarted).Milliseconds()

	requestStarted := time.Now()
	resp, err := s.doOpenAIUpstream(upstreamReq, resolveAccountProxyURL(account), account)
	logger.FromContext(ctx).Info(
		"OpenAI Live upstream create timing",
		zap.Int64("account_id", account.ID),
		zap.Int64("prepare_ms", prepareMs),
		zap.Int64("request_ms", time.Since(requestStarted).Milliseconds()),
	)
	if err != nil {
		logLiveCreateStageFailure(ctx, account.ID, "upstream_transport", err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, liveUpstreamBodyLimit+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(responseBody) > liveUpstreamBodyLimit {
		return nil, errors.New("live upstream response is too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logLiveUpstreamFailure(ctx, account.ID, resp.StatusCode, resp.Header, responseBody)
		return nil, &UpstreamFailoverError{
			StatusCode:      resp.StatusCode,
			ResponseBody:    responseBody,
			ResponseHeaders: resp.Header.Clone(),
		}
	}
	callID, err := liveCallIDFromLocation(resp.Header.Get("Location"))
	if err != nil {
		return nil, err
	}
	return &LiveCallCreated{
		SDP:               responseBody,
		CallID:            callID,
		Location:          resp.Header.Get("Location"),
		UpstreamSessionID: upstreamSessionID,
		UpstreamThreadID:  upstreamThreadID,
	}, nil
}

func logLiveCreateStageFailure(ctx context.Context, accountID int64, stage string, err error) {
	logger.FromContext(ctx).Warn(
		"OpenAI Live 创建阶段失败",
		zap.Int64("account_id", accountID),
		zap.String("stage", stage),
		zap.String("error_type", fmt.Sprintf("%T", err)),
	)
}

func logLiveUpstreamFailure(
	ctx context.Context,
	accountID int64,
	statusCode int,
	headers http.Header,
	body []byte,
) {
	errorType := strings.TrimSpace(gjson.GetBytes(body, "error.type").String())
	errorCode := strings.TrimSpace(gjson.GetBytes(body, "error.code").String())
	errorMessage := strings.TrimSpace(gjson.GetBytes(body, "error.message").String())
	if errorType == "" {
		errorType = strings.TrimSpace(gjson.GetBytes(body, "type").String())
	}
	if errorCode == "" {
		errorCode = strings.TrimSpace(gjson.GetBytes(body, "code").String())
	}
	if errorMessage == "" {
		errorMessage = strings.TrimSpace(gjson.GetBytes(body, "message").String())
	}
	if errorMessage == "" {
		errorMessage = strings.TrimSpace(gjson.GetBytes(body, "detail").String())
	}

	logger.FromContext(ctx).Warn(
		"OpenAI Live 上游拒绝请求",
		zap.Int64("account_id", accountID),
		zap.Int("upstream_status_code", statusCode),
		zap.String("upstream_error_type", truncateOpenAIWSLogValue(errorType, 120)),
		zap.String("upstream_error_code", truncateOpenAIWSLogValue(errorCode, 120)),
		zap.String("upstream_error_message", truncateOpenAIWSLogValue(errorMessage, 300)),
		zap.String("upstream_content_type", truncateOpenAIWSLogValue(headers.Get("Content-Type"), 120)),
		zap.String("upstream_server", truncateOpenAIWSLogValue(headers.Get("Server"), 120)),
		zap.String("upstream_cf_mitigated", truncateOpenAIWSLogValue(headers.Get("Cf-Mitigated"), 120)),
		zap.String("upstream_cf_ray", truncateOpenAIWSLogValue(headers.Get("Cf-Ray"), 120)),
		zap.String("upstream_request_id", truncateOpenAIWSLogValue(headers.Get("X-Request-Id"), 120)),
	)
}

func liveCallIDFromLocation(location string) (string, error) {
	location = strings.TrimSpace(location)
	if location == "" {
		return "", errors.New("live upstream response has no Location")
	}
	parsed, err := url.Parse(location)
	if err != nil {
		return "", fmt.Errorf("parse live Location: %w", err)
	}
	callID := strings.TrimSpace(path.Base(strings.TrimSuffix(parsed.Path, "/")))
	if callID == "" || callID == "." || callID == "codex" {
		return "", errors.New("live upstream Location has no call id")
	}
	return callID, nil
}

func applyLiveUpstreamIdentityHeaders(headers http.Header, sessionID, threadID string) (string, string) {
	headers.Set("OpenAI-Alpha", "quicksilver=v2")
	ensureCodexIdentityHeaders(headers)
	enforceCodexIdentityHeaders(headers)
	if strings.TrimSpace(sessionID) == "" {
		sessionID = strings.TrimSpace(headers.Get("session-id"))
	}
	if sessionID == "" {
		sessionID = uuid.NewString()
	}
	if strings.TrimSpace(threadID) == "" {
		threadID = strings.TrimSpace(headers.Get("thread-id"))
	}
	if threadID == "" {
		threadID = uuid.NewString()
	}
	headers.Set("session-id", sessionID)
	headers.Set("thread-id", threadID)
	// Realtime/Live 不使用 Responses 的实验头。
	headers.Del("OpenAI-Beta")
	return sessionID, threadID
}

func (s *OpenAIGatewayService) liveSidebandHeaders(
	ctx context.Context,
	account *Account,
	record *LiveCallRecord,
) (http.Header, error) {
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	headers, err := s.buildOpenAIAuthenticationHeaders(ctx, account, token)
	if err != nil {
		return nil, err
	}
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, headers, account); err != nil {
		return nil, err
	}
	attestation, err := s.decryptLiveAttestation(record)
	if err != nil {
		return nil, err
	}
	headers.Set(liveAttestationHeader, attestation)
	// The direct OpenAI Live sideband is its own protocol leg. Match the
	// validated LiveKit/Inferno candidate: keep the creation identity in the
	// local record for diagnostics, but generate a fresh pair for this socket.
	applyLiveUpstreamIdentityHeaders(headers, "", "")
	return headers, nil
}

func (s *OpenAIGatewayService) dialLiveSideband(ctx context.Context, record *LiveCallRecord) (liveFrameConn, error) {
	account, err := s.accountRepo.GetByID(ctx, record.AccountID)
	if err != nil {
		return nil, err
	}
	if account == nil || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityLive) {
		return nil, ErrLiveUnavailable
	}
	headers, err := s.liveSidebandHeaders(ctx, account, record)
	if err != nil {
		return nil, err
	}
	target := strings.TrimRight(openAILiveSidebandBaseURL, "/") + "/" + url.PathEscape(record.CallID)
	conn, status, responseHeaders, err := s.getOpenAIWSPassthroughDialer().Dial(ctx, target, headers, resolveAccountProxyURL(account))
	if err != nil {
		var handshakeErr *openAIWSHandshakeError
		var responseBody []byte
		if errors.As(err, &handshakeErr) && handshakeErr != nil {
			responseBody = handshakeErr.Body
		}
		logLiveUpstreamFailure(ctx, account.ID, status, responseHeaders, responseBody)
		// A sideband handshake is bound to the upstream call and its account
		// identity. Authentication/edge rejection (401/403) and a missing or
		// expired call (404/410) cannot recover by redialing the same call ID.
		// Return the terminal lifecycle sentinel so the proxy and observer close
		// the Dograh session instead of retrying stale audio until ExpiresAt.
		if liveSidebandHandshakeIsTerminal(status) {
			return nil, fmt.Errorf("dial live sideband (status %d): %w", status, ErrLiveCallNotFound)
		}
		return nil, fmt.Errorf("dial live sideband (status %d): %w", status, err)
	}
	raw, ok := conn.(liveFrameConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("live sideband transport does not support raw frames")
	}
	return raw, nil
}

func liveSidebandHandshakeIsTerminal(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	default:
		return false
	}
}

func (s *OpenAIGatewayService) GetLiveCallForIdentity(
	ctx context.Context,
	callID string,
	identity LiveCallIdentity,
) (*LiveCallRecord, error) {
	store, err := s.liveStore()
	if err != nil {
		return nil, err
	}
	record, err := store.GetLiveCall(ctx, hashLiveCallID(callID))
	if err != nil {
		return nil, err
	}
	if record.CallID != callID ||
		record.APIKeyID != identity.APIKeyID ||
		record.UserID != identity.UserID ||
		record.GroupID != liveGroupID(identity.GroupID) {
		return nil, ErrLiveIdentityMismatch
	}
	if record.Controller == LiveControllerClosed {
		return nil, ErrLiveCallNotFound
	}
	return record, nil
}

// ProxyLiveSideband 让认证后的客户端接管控制连接；媒体始终不经过这里。
func (s *OpenAIGatewayService) ProxyLiveSideband(
	ctx context.Context,
	record *LiveCallRecord,
	downstream *coderws.Conn,
) error {
	if record == nil || downstream == nil {
		return ErrLiveCallNotFound
	}
	store, err := s.liveStore()
	if err != nil {
		return err
	}
	owner := uuid.NewString()
	claimed, err := store.ClaimLiveController(ctx, record.CallHash, LiveControllerProxy, owner)
	if err != nil {
		return err
	}
	if !claimed {
		return ErrLiveControllerChanged
	}

	// observer 轮询到接管状态后会关闭旧控制连接；同一个 call 可重新加入。
	// In-process observers, and an older proxy of the same call, hand over at once
	// instead of after a poll interval.
	handoverStarted := time.Now()
	awaitLiveObserverRelease(record.CallHash)
	handoverMs := time.Since(handoverStarted).Milliseconds()
	// Registered after the wait so this proxy does not hand over to itself; a newer
	// sideband for the call requests it and waits for its upstream to close.
	takeover := registerLiveTakeover(record.CallHash)
	defer takeover.release(record.CallHash)
	dialStarted := time.Now()
	upstream, err := s.dialLiveSideband(ctx, record)
	logger.FromContext(ctx).Info(
		"OpenAI Live sideband timing",
		zap.Int64("account_id", record.AccountID),
		zap.Int64("handover_ms", handoverMs),
		zap.Int64("dial_ms", time.Since(dialStarted).Milliseconds()),
		zap.Bool("dialed", err == nil),
	)
	if err != nil {
		_, _ = store.ReleaseLiveController(context.Background(), record.CallHash, owner)
		go s.observeLiveCall(record)
		return err
	}
	defer func() { _ = upstream.Close() }()
	downstream.SetReadLimit(openAIWSMessageReadLimitBytes)

	proxyCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		// A newer proxy in this process asks through the takeover map; one in another
		// gateway instance can only be seen as a different owner in the store.
		ownerCheck := time.NewTicker(time.Duration(liveProxyOwnerCheckInterval.Load()))
		defer ownerCheck.Stop()
		for {
			select {
			case <-takeover.requested:
			case <-ownerCheck.C:
				latest, getErr := store.GetLiveCall(proxyCtx, record.CallHash)
				if getErr != nil || latest.Controller != LiveControllerProxy || latest.ControllerOwner == owner {
					continue
				}
			case <-proxyCtx.Done():
				return
			}
			logger.FromContext(ctx).Info("OpenAI Live sideband replaced by a newer connection",
				zap.Int64("account_id", record.AccountID))
			cancel(ErrLiveControllerChanged)
			return
		}
	}()
	errCh := make(chan error, 2)
	go func() {
		for {
			messageType, payload, readErr := downstream.Read(proxyCtx)
			if readErr != nil {
				errCh <- readErr
				return
			}
			if writeErr := upstream.WriteFrame(proxyCtx, messageType, payload); writeErr != nil {
				errCh <- writeErr
				return
			}
		}
	}()
	go func() {
		for {
			messageType, payload, readErr := upstream.ReadFrame(proxyCtx)
			if readErr != nil {
				errCh <- liveSidebandReadError(readErr)
				return
			}
			if writeErr := downstream.Write(proxyCtx, messageType, payload); writeErr != nil {
				errCh <- writeErr
				return
			}
			if messageType == coderws.MessageText {
				eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
				if eventType == "session.closed" || eventType == "session.ended" {
					errCh <- ErrLiveCallNotFound
					return
				}
			}
		}
	}()

	runErr := s.runLiveController(proxyCtx, record, upstream, errCh)
	// A read error from the cancelled sockets can win the select over the cause.
	replaced := errors.Is(context.Cause(proxyCtx), ErrLiveControllerChanged)
	cancel(nil)
	if replaced || errors.Is(runErr, ErrLiveControllerChanged) {
		// The newer proxy owns the call now; nothing to release or observe.
		return ErrLiveControllerChanged
	}
	_, _ = store.ReleaseLiveController(context.Background(), record.CallHash, owner)
	if liveSessionEnded(runErr) || !time.Now().Before(record.ExpiresAt) {
		s.finalizeLiveCall(record)
		return runErr
	}
	go s.observeLiveCall(record)
	return runErr
}

// liveSessionEnded 判断控制连接的退出原因是否意味着会话已终结（应 finalize：写
// usage log 并释放租约），而不是可以交给 observer 重连的临时错误。
//
// ErrLiveUnavailable 在控制循环里只会来自租约续租失败。RefreshLiveLease 的 Lua 在
// leaseID 被 GC 后不会重新写入，重连也拿不回并发槽 —— 若按临时错误重试，会话会以
// 约 1 秒一轮的节奏空转到 ExpiresAt，期间持着上游连接却不计入任何并发限制。
func liveSessionEnded(err error) bool {
	return errors.Is(err, ErrLiveCallNotFound) ||
		errors.Is(err, ErrLiveUnavailable) ||
		errors.Is(err, context.DeadlineExceeded)
}

func (s *OpenAIGatewayService) runLiveController(
	ctx context.Context,
	record *LiveCallRecord,
	upstream liveFrameConn,
	errCh <-chan error,
) error {
	refreshTicker := time.NewTicker(liveLeaseRefreshInterval)
	defer refreshTicker.Stop()
	maxTimer := time.NewTimer(time.Until(record.ExpiresAt))
	defer maxTimer.Stop()
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case err := <-errCh:
			return err
		case <-maxTimer.C:
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = upstream.WriteFrame(closeCtx, coderws.MessageText, []byte(`{"type":"session.close"}`))
			cancel()
			return context.DeadlineExceeded
		case <-refreshTicker.C:
			if !s.refreshLiveLease(record) {
				return ErrLiveUnavailable
			}
		}
	}
}

func (s *OpenAIGatewayService) observeLiveCall(record *LiveCallRecord) {
	if record == nil {
		return
	}
	store, err := s.liveStore()
	if err != nil {
		return
	}
	owner := uuid.NewString()
	claimed, claimErr := store.ClaimLiveController(context.Background(), record.CallHash, LiveControllerObserver, owner)
	if claimErr != nil {
		// store 报错时无法确认控制权归属，不能静默退出：若 claim 实际已生效而
		// observer 消失，租约与 usage log 都会丢。兜底 finalize 是幂等的，即使
		// 控制权在他人手上也只会在到期后落一次库。
		s.finalizeLiveCallAfterExpiry(record)
		return
	}
	if !claimed {
		return
	}
	takeover := registerLiveTakeover(record.CallHash)
	defer takeover.release(record.CallHash)
	observerCtx, cancelObserver := context.WithCancel(context.Background())
	defer cancelObserver()
	go func() {
		select {
		case <-takeover.requested:
			cancelObserver()
		case <-observerCtx.Done():
		}
	}()
	storeErrStreak := 0
	for {
		latest, getErr := store.GetLiveCall(context.Background(), record.CallHash)
		if getErr != nil {
			// 记录已被清理（closed TTL 到期）不是故障，直接退出。
			if errors.Is(getErr, ErrLiveCallNotFound) {
				return
			}
			// store 抖动不等于控制权被接管：有限次重试；仍失败则按
			// record.ExpiresAt 兜底 finalize，保证 usage log 与租约释放不丢。
			storeErrStreak++
			if storeErrStreak >= liveObserverStoreRetryLimit {
				s.finalizeLiveCallAfterExpiry(record)
				return
			}
			time.Sleep(liveObserverStoreRetryInterval)
			continue
		}
		storeErrStreak = 0
		record = latest
		if record.Controller != LiveControllerObserver {
			return
		}
		if !time.Now().Before(record.ExpiresAt) {
			s.finalizeLiveCall(record)
			return
		}
		upstream, dialErr := s.dialLiveSideband(observerCtx, record)
		if dialErr != nil {
			if observerCtx.Err() != nil {
				return // a proxy is taking the call over
			}
			// A 404/410 from the upstream sideband is wrapped as
			// ErrLiveCallNotFound by dialLiveSideband.  The upstream call is
			// already gone; redialing the same call ID only creates a noisy
			// retry loop and keeps the lease alive until expiry.  Finalize it
			// immediately so the usage record and concurrency lease settle.
			if liveSessionEnded(dialErr) {
				s.finalizeLiveCall(record)
				return
			}
			if !s.waitForLiveObserverRetry(record) {
				return
			}
			continue
		}
		runErr := s.runLiveObserverConnection(record, upstream, takeover.requested)
		_ = upstream.Close()
		if errors.Is(runErr, ErrLiveControllerChanged) {
			return
		}
		if liveSessionEnded(runErr) {
			s.finalizeLiveCall(record)
			return
		}
		if !s.waitForLiveObserverRetry(record) {
			return
		}
	}
}

func (s *OpenAIGatewayService) runLiveObserverConnection(record *LiveCallRecord, upstream liveFrameConn, takeover <-chan struct{}) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frameCh := make(chan []byte, 1)
	errCh := make(chan error, 1)
	go func() {
		for {
			messageType, payload, err := upstream.ReadFrame(ctx)
			if err != nil {
				select {
				case errCh <- liveSidebandReadError(err):
				case <-ctx.Done():
				}
				return
			}
			if messageType == coderws.MessageText {
				select {
				case frameCh <- payload:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	refreshTicker := time.NewTicker(liveLeaseRefreshInterval)
	defer refreshTicker.Stop()
	controllerTicker := time.NewTicker(liveObserverPollInterval)
	defer controllerTicker.Stop()
	maxTimer := time.NewTimer(time.Until(record.ExpiresAt))
	defer maxTimer.Stop()
	store, _ := s.liveStore()
	for {
		select {
		case payload := <-frameCh:
			eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
			if eventType == "session.closed" || eventType == "session.ended" {
				return ErrLiveCallNotFound
			}
		case err := <-errCh:
			return err
		case <-takeover:
			return ErrLiveControllerChanged
		case <-controllerTicker.C:
			controller, err := store.GetLiveController(context.Background(), record.CallHash)
			if err != nil {
				return err
			}
			if controller != LiveControllerObserver {
				return ErrLiveControllerChanged
			}
		case <-refreshTicker.C:
			if !s.refreshLiveLease(record) {
				return ErrLiveUnavailable
			}
		case <-maxTimer.C:
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = upstream.WriteFrame(closeCtx, coderws.MessageText, []byte(`{"type":"session.close"}`))
			closeCancel()
			return context.DeadlineExceeded
		}
	}
}

func (s *OpenAIGatewayService) waitForLiveObserverRetry(record *LiveCallRecord) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	<-timer.C
	store, err := s.liveStore()
	if err != nil {
		return false
	}
	controller, getErr := store.GetLiveController(context.Background(), record.CallHash)
	if getErr != nil && !errors.Is(getErr, ErrLiveCallNotFound) {
		// store 报错不等于控制权被接管：返回 true 交回 observeLiveCall 循环顶部，
		// 由它对 store 故障做有限次重试与 ExpiresAt 兜底 finalize。在这里返回
		// false 会让 Redis 抖动时会话静默结束、不留记录。
		return true
	}
	// 过期不在此处判定：返回 true 让调用方回到循环顶部的过期分支，由它 finalize
	// （写 usage log + 释放租约）。在这里直接返回 false 会让会话静默结束、不留记录。
	return getErr == nil && controller == LiveControllerObserver
}

// finalizeLiveCallAfterExpiry 是 store 持续报错、observer 无法继续观察时的兜底：
// 等到会话最长时限 ExpiresAt 再 finalize，保证 usage log 与租约释放最迟在会话到期
// 时完成。MarkLiveCallClosed 的 first 语义保证与其他恢复路径不会重复落库。
func (s *OpenAIGatewayService) finalizeLiveCallAfterExpiry(record *LiveCallRecord) {
	if record == nil {
		return
	}
	if wait := time.Until(record.ExpiresAt); wait > 0 {
		time.Sleep(wait)
	}
	s.finalizeLiveCall(record)
}

func (s *OpenAIGatewayService) refreshLiveLease(record *LiveCallRecord) bool {
	if record == nil {
		return false
	}
	if record.reservation != nil {
		ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
		defer cancel()
		refreshed, err := record.reservation.Refresh(ctx)
		return err == nil && refreshed
	}
	if record.ConcurrencyPolicySnapshotPresent {
		if cache, ok := s.policyAdmissionCacheForLiveRecord(); ok {
			ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
			defer cancel()
			refreshed, err := cache.RefreshConcurrency(ctx, liveAdmissionRequestForRecord(record))
			return err == nil && refreshed
		}
	}
	cache, err := s.liveConcurrencyCache()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
	defer cancel()
	refreshed, err := cache.RefreshLiveLease(ctx, record.AccountID, record.UserID, record.APIKeyID, record.LeaseID)
	return err == nil && refreshed
}

func (s *OpenAIGatewayService) releaseLiveLease(accountID, userID, apiKeyID int64, leaseID string) {
	cache, err := s.liveConcurrencyCache()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
	defer cancel()
	_ = cache.ReleaseLiveLease(ctx, accountID, userID, apiKeyID, leaseID)
}

func (s *OpenAIGatewayService) releaseLiveLeaseForRecord(record *LiveCallRecord) {
	if record == nil {
		return
	}
	if record.reservation != nil {
		_ = record.reservation.Release(context.Background())
		return
	}
	if record.ConcurrencyPolicySnapshotPresent {
		if cache, ok := s.policyAdmissionCacheForLiveRecord(); ok {
			ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
			defer cancel()
			_ = cache.ReleaseConcurrency(ctx, liveAdmissionRequestForRecord(record))
			return
		}
	}
	s.releaseLiveLease(record.AccountID, record.UserID, record.APIKeyID, record.LeaseID)
}

func (s *OpenAIGatewayService) policyAdmissionCacheForLiveRecord() (ConcurrencyAdmissionCache, bool) {
	if s == nil || s.concurrencyService == nil || s.concurrencyService.cache == nil {
		return nil, false
	}
	cache, ok := s.concurrencyService.cache.(ConcurrencyAdmissionCache)
	return cache, ok && cache != nil
}

func liveAdmissionRequestForRecord(record *LiveCallRecord) ConcurrencyAdmissionRequest {
	return ConcurrencyAdmissionRequest{
		AccountID: record.AccountID,
		AccountPolicy: ConcurrencyPolicy{
			Shared:  record.AccountConcurrency,
			Live:    cloneOptionalInt(record.AccountLiveConcurrency),
			Request: cloneOptionalInt(record.AccountRequestConcurrency),
		},
		AccountGeneration: record.AccountConcurrencyPolicyGeneration,
		UserID:            record.UserID,
		UserPolicy: ConcurrencyPolicy{
			Shared:  record.UserConcurrency,
			Live:    cloneOptionalInt(record.UserLiveConcurrency),
			Request: cloneOptionalInt(record.UserRequestConcurrency),
		},
		UserGeneration: record.UserConcurrencyPolicyGeneration,
		APIKeyID:       record.APIKeyID,
		Class:          ConcurrencyClassLive,
		ReservationID:  record.LeaseID,
	}
}

func (s *OpenAIGatewayService) finalizeLiveCall(record *LiveCallRecord) {
	if record == nil {
		return
	}
	store, err := s.liveStore()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveRedisOperationTimeout)
	first, err := store.MarkLiveCallClosed(ctx, record.CallHash, liveClosedRecordTTL)
	cancel()
	if err != nil || !first {
		return
	}
	s.releaseLiveLeaseForRecord(record)
	if s.usageLogRepo == nil {
		return
	}
	duration := int(time.Since(record.CreatedAt).Milliseconds())
	if duration < 0 {
		duration = 0
	}
	inboundEndpoint := record.InboundEndpoint
	upstreamEndpoint := "/backend-api/codex/realtime/calls"
	userAgent := record.UserAgent
	ipAddress := record.IPAddress
	billingType := int8(BillingTypeBalance)
	if record.SubscriptionID > 0 {
		billingType = BillingTypeSubscription
	}
	// TODO(billing): Live 会话目前不计费：TotalCost/ActualCost 恒为 0，完全绕过
	// recordUsageCore/applyUsageBilling，余额模式下极低余额也能反复开启最长
	// liveMaxSessionDuration 的会话。若确认按时长计费，应在此接入计费管道；
	// 若确认有意免费，删除本注释即可（零值行为由
	// TestFinalizeLiveCallIsIdempotentAndWritesZeroUsage 锁定）。
	//
	// 这是该会话唯一一次落库机会（MarkLiveCallClosed 已标记 first），失败即永久
	// 丢失，因此走带日志与同步兜底的 writeUsageLogBestEffort（issue #3656）。
	writeUsageLogBestEffort(context.Background(), s.usageLogRepo, &UsageLog{
		UserID:           record.UserID,
		APIKeyID:         record.APIKeyID,
		AccountID:        record.AccountID,
		RequestID:        record.CallHash,
		Model:            record.Model,
		RequestedModel:   record.Model,
		GroupID:          liveOptionalID(record.GroupID),
		SubscriptionID:   liveOptionalID(record.SubscriptionID),
		RateMultiplier:   1,
		BillingType:      billingType,
		RequestType:      RequestTypeLive,
		DurationMs:       &duration,
		UserAgent:        &userAgent,
		IPAddress:        &ipAddress,
		InboundEndpoint:  &inboundEndpoint,
		UpstreamEndpoint: &upstreamEndpoint,
		CreatedAt:        record.CreatedAt,
	}, "service.openai_live")
}
