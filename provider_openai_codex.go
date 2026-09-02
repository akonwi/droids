package droids

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
)

const (
	defaultOpenAICodexResponsesBaseURL = defaultOpenAICodexBaseURL + "/codex"
	defaultOpenAICodexOriginator       = "droids"
	openAICodexExpirySkew              = 30 * time.Second
)

// OpenAICodexAccess is the short-lived credential needed for one request to
// ChatGPT's Codex backend. Refresh tokens must remain with the application and
// must never be returned here.
type OpenAICodexAccess struct {
	AccessToken string
	AccountID   string
	ExpiresAt   time.Time
	// FedRAMP routes a regulated ChatGPT account through its required backend.
	// OAuth helpers populate this from trusted token metadata.
	FedRAMP bool
}

// OpenAICodexAccessSource resolves current access credentials. Implementations
// should refresh with clock skew, coalesce concurrent refreshes, persist a
// rotated refresh token before returning the replacement access token, and
// prevent a persisted transcript from silently changing ChatGPT accounts.
type OpenAICodexAccessSource interface {
	Access(context.Context) (OpenAICodexAccess, error)
}

// OpenAICodexAccessSourceFunc adapts a function to OpenAICodexAccessSource.
type OpenAICodexAccessSourceFunc func(context.Context) (OpenAICodexAccess, error)

// OpenAICodexAccessError lets an access source expose a stable recovery class
// and an explicitly safe public message. Unknown source errors are redacted and
// treated as transport failures.
type OpenAICodexAccessError struct {
	Kind          ErrorKind
	PublicMessage string
}

func (e *OpenAICodexAccessError) Error() string {
	if e == nil || e.PublicMessage == "" {
		return "OpenAI Codex credentials are unavailable"
	}
	return e.PublicMessage
}

// Access resolves current OpenAI Codex access credentials.
func (f OpenAICodexAccessSourceFunc) Access(ctx context.Context) (OpenAICodexAccess, error) {
	if f == nil {
		return OpenAICodexAccess{}, &OpenAICodexAccessError{
			Kind:          ErrorAuthentication,
			PublicMessage: "OpenAI Codex access source is not configured",
		}
	}
	return f(ctx)
}

// OpenAICodex configures the experimental ChatGPT-backed Codex Responses
// provider. The credential-bearing endpoint is intentionally fixed; unlike
// OpenAI, this config has no BaseURL, arbitrary headers, or SDK options.
type OpenAICodex struct {
	AccessSource OpenAICodexAccessSource
	// Originator identifies the application making the request. It defaults to
	// "droids"; applications embedding Droids should use their own truthful id.
	Originator string
	// HTTPClient optionally customizes transport behavior. Redirects are always
	// disabled so bearer credentials cannot be forwarded to another origin.
	HTTPClient *http.Client

	// responsesBaseURL exists only for same-package transport tests. Production
	// callers cannot redirect ChatGPT OAuth credentials to another endpoint.
	responsesBaseURL string
	now              func() time.Time
}

func (c OpenAICodex) build() (providerEntry, error) {
	if c.AccessSource == nil {
		return providerEntry{}, fmt.Errorf("droids: OpenAICodex.AccessSource is required")
	}
	if source, ok := c.AccessSource.(OpenAICodexAccessSourceFunc); ok && source == nil {
		return providerEntry{}, fmt.Errorf("droids: OpenAICodex.AccessSource is nil")
	}
	originator := c.Originator
	if originator == "" {
		originator = defaultOpenAICodexOriginator
	}
	if !validCodexHeaderValue(originator) {
		return providerEntry{}, fmt.Errorf("droids: OpenAICodex.Originator is not a valid header value")
	}
	baseURL := c.responsesBaseURL
	if baseURL == "" {
		baseURL = defaultOpenAICodexResponsesBaseURL
	}
	now := c.now
	if now == nil {
		now = time.Now
	}

	models := make(map[string]Model, len(builtinOpenAICodexModels))
	for _, model := range builtinOpenAICodexModels {
		models[model.ID] = cloneModel(model)
	}
	impl := &openAICodexProvider{
		accessSource: c.AccessSource,
		originator:   originator,
		httpClient:   noRedirectHTTPClient(c.HTTPClient),
		baseURL:      baseURL,
		now:          now,
	}
	return providerEntry{
		id:              "openai-codex",
		models:          models,
		canonicalModels: true,
		stream:          impl.stream,
		baseURL:         defaultOpenAICodexBaseURL,
	}, nil
}

type openAICodexProvider struct {
	accessSource OpenAICodexAccessSource
	originator   string
	httpClient   *http.Client
	baseURL      string
	now          func() time.Time
}

func (p *openAICodexProvider) stream(ctx context.Context, model Model, req Request, _ callOptions) Stream {
	s := newPipeStream()
	go p.run(ctx, model, req, s)
	return s
}

func (p *openAICodexProvider) run(ctx context.Context, model Model, req Request, s *pipeStream) {
	defer s.finish()
	emitOpenAIStreamStart(s, model)

	access, err := p.accessSource.Access(ctx)
	if err != nil {
		message := "OpenAI Codex credentials are unavailable"
		kind := ErrorTransport
		var accessErr *OpenAICodexAccessError
		if errors.As(err, &accessErr) {
			if accessErr.PublicMessage != "" {
				message = accessErr.PublicMessage
			}
			if accessErr.Kind != "" {
				kind = accessErr.Kind
			}
		}
		final := responseErrorMessage(model, ctx, message)
		if ctx.Err() == nil {
			final.ErrorKind = kind
		}
		emitOpenAITerminal(s, final, true)
		return
	}
	if err := validateOpenAICodexAccess(access, p.now()); err != nil {
		final := responseErrorMessage(model, ctx, err.Error())
		final.ErrorKind = ErrorAuthentication
		emitOpenAITerminal(s, final, true)
		return
	}
	if err := validateOpenAICodexContent(model, req.Messages); err != nil {
		final := responseErrorMessage(model, ctx, err.Error())
		final.ErrorKind = ErrorProtocol
		emitOpenAITerminal(s, final, true)
		return
	}
	params, err := buildOpenAICodexResponseParams(model, req)
	if err != nil {
		final := responseErrorMessage(model, ctx, err.Error())
		final.ErrorKind = ErrorProtocol
		emitOpenAITerminal(s, final, true)
		return
	}

	clientOptions := []option.RequestOption{
		option.WithAPIKey(access.AccessToken),
		// Codex model requests are not known to be idempotent. Never let the SDK
		// replay a POST after a transport, rate-limit, or server failure.
		option.WithMaxRetries(0),
		option.WithBaseURL(p.baseURL),
		option.WithHTTPClient(p.httpClient),
		option.WithHeader("chatgpt-account-id", access.AccountID),
		option.WithHeader("originator", p.originator),
		option.WithHeader("OpenAI-Beta", "responses=experimental"),
		option.WithHeader("Accept", "text/event-stream"),
		option.WithHeader("User-Agent", "droids/openai-codex"),
	}
	if openAICodexFedRAMP(access) {
		clientOptions = append(clientOptions, option.WithHeader("X-OpenAI-Fedramp", "true"))
	}
	client := openai.NewClient(clientOptions...)
	stream := client.Responses.NewStreaming(ctx, params)
	defer stream.Close()
	consumeOpenAIResponseStream(ctx, model, stream, s, openAIResponsesProfile{
		name:     "OpenAI Codex",
		classify: classifyOpenAICodexError,
	})
}

func buildOpenAICodexResponseParams(model Model, req Request) (responses.ResponseNewParams, error) {
	params, err := buildOpenAIResponseParams(model, req)
	if err != nil {
		return responses.ResponseNewParams{}, err
	}
	if req.SystemPrompt == "" {
		params.Instructions = param.NewOpt("You are a helpful assistant.")
	}
	// ChatGPT's Codex endpoint currently rejects the public Responses API's
	// max_output_tokens field. Droids rejects explicit allowances for these
	// models and uses its internal default only for context reservation.
	params.MaxOutputTokens = param.Opt[int64]{}
	params.ParallelToolCalls = param.NewOpt(true)
	params.ToolChoice.OfToolChoiceMode = param.NewOpt(responses.ToolChoiceOptionsAuto)
	params.Text.Verbosity = responses.ResponseTextConfigVerbosityLow

	// The ChatGPT Codex dialect maps Droids' smallest explicit effort to low.
	switch req.Reasoning {
	case "none", "off":
		params.Reasoning.Effort = shared.ReasoningEffortNone
		params.Reasoning.Summary = ""
	case "minimal":
		params.Reasoning.Effort = shared.ReasoningEffortLow
		params.Reasoning.Summary = shared.ReasoningSummaryAuto
	}
	return params, nil
}

func validateOpenAICodexAccess(access OpenAICodexAccess, now time.Time) error {
	if access.AccessToken == "" || access.AccessToken != strings.TrimSpace(access.AccessToken) {
		return fmt.Errorf("OpenAI Codex access token is missing or malformed")
	}
	if access.AccountID == "" || access.AccountID != strings.TrimSpace(access.AccountID) {
		return fmt.Errorf("OpenAI Codex account id is missing or malformed")
	}
	if !access.ExpiresAt.IsZero() && !access.ExpiresAt.After(now.Add(openAICodexExpirySkew)) {
		return fmt.Errorf("OpenAI Codex access token is expired or expires too soon")
	}
	if claimed, ok, _, _, err := openAICodexClaimedAccount(access.AccessToken); err != nil {
		return fmt.Errorf("OpenAI Codex access token has malformed account metadata")
	} else if ok && claimed != access.AccountID {
		return fmt.Errorf("OpenAI Codex access token and account id do not match")
	}
	return nil
}

func openAICodexFedRAMP(access OpenAICodexAccess) bool {
	_, _, claimed, known, err := openAICodexClaimedAccount(access.AccessToken)
	return access.FedRAMP || (err == nil && known && claimed)
}

func openAICodexClaimedAccount(token string) (accountID string, hasAccount, fedRAMP, hasFedRAMP bool, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false, false, false, nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false, false, false, err
	}
	var claims map[string]json.RawMessage
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", false, false, false, err
	}
	value, exists := claims["https://api.openai.com/auth"]
	if !exists {
		return "", false, false, false, nil
	}
	var auth struct {
		AccountID string `json:"chatgpt_account_id"`
		FedRAMP   *bool  `json:"chatgpt_account_is_fedramp"`
	}
	if err := json.Unmarshal(value, &auth); err != nil {
		return "", false, false, false, err
	}
	if auth.FedRAMP != nil {
		fedRAMP, hasFedRAMP = *auth.FedRAMP, true
	}
	return auth.AccountID, auth.AccountID != "", fedRAMP, hasFedRAMP, nil
}

func validateOpenAICodexContent(model Model, messages []Message) error {
	for _, message := range messages {
		var content []Content
		switch value := message.(type) {
		case UserMessage:
			content = value.Content
		case ToolResultMessage:
			content = value.Content
		default:
			continue
		}
		for _, block := range content {
			switch value := block.(type) {
			case ImageContent:
				if !containsString(model.Input, "image") {
					return fmt.Errorf("openai-codex: model %q does not support image input", model.ID)
				}
			case FileContent:
				if !isImageMediaType(value.MediaType) {
					return fmt.Errorf("openai-codex: files other than images are not supported")
				}
				if !containsString(model.Input, "image") {
					return fmt.Errorf("openai-codex: model %q does not support image input", model.ID)
				}
			}
		}
	}
	return nil
}

func classifyOpenAICodexError(status int, code, message string) ErrorKind {
	value := strings.ToLower(code + " " + message)
	switch {
	case status == http.StatusUnauthorized,
		strings.Contains(value, "invalid_token"),
		strings.Contains(value, "invalid api key"),
		strings.Contains(value, "authentication"):
		return ErrorAuthentication
	case strings.Contains(value, "usage_limit_reached"),
		strings.Contains(value, "usage_not_included"),
		strings.Contains(value, "chatgpt usage limit"):
		return ErrorUsageLimit
	case status == http.StatusForbidden,
		strings.Contains(value, "entitlement"),
		strings.Contains(value, "permission"):
		return ErrorEntitlement
	case status == http.StatusTooManyRequests,
		strings.Contains(value, "rate_limit"):
		return ErrorRateLimit
	case status >= 500:
		return ErrorTransport
	default:
		return ErrorProtocol
	}
}

func noRedirectHTTPClient(base *http.Client) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("droids: OpenAI Codex endpoint redirects are disabled")
	}
	return &client
}

func validCodexHeaderValue(value string) bool {
	if value == "" || value != strings.TrimSpace(value) {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
