package droids

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenAICodexStreamsResponsesDialect(t *testing.T) {
	requestBody := make(chan map[string]any, 1)
	requestHeaders := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/backend-api/codex/responses" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer request.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		requestBody <- body
		requestHeaders <- request.Header.Clone()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"sequence_number\":1,\"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":\"Hello from Codex\"}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_item.done\",\"sequence_number\":2,\"output_index\":0,\"item\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"status\":\"completed\",\"phase\":\"final_answer\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hello from Codex\",\"annotations\":[]}]}}\n\n")
		// Codex may omit output here, so the provider must use output_item.done.
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"sequence_number\":3,\"response\":{\"id\":\"resp_codex\",\"object\":\"response\",\"created_at\":1,\"model\":\"gpt-5.6-sol\",\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"input_tokens_details\":{\"cached_tokens\":4},\"output_tokens\":3,\"output_tokens_details\":{\"reasoning_tokens\":1},\"total_tokens\":13}}}\n\n")
	}))
	defer server.Close()

	providers, err := NewProviders(OpenAICodex{
		AccessSource: OpenAICodexAccessSourceFunc(func(context.Context) (OpenAICodexAccess, error) {
			return OpenAICodexAccess{AccessToken: "access-token", AccountID: "account-1", FedRAMP: true}, nil
		}),
		Originator: "kit",
		HTTPClient: server.Client(),
		responsesBaseURL: server.URL +
			"/backend-api/codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	model, ok := providers.Model("openai-codex/gpt-5.6-sol")
	if !ok {
		t.Fatal("Codex model did not resolve")
	}
	stream := providers.Stream(context.Background(), model, Request{
		Messages:     []Message{UserMessage{Content: []Content{TextContent{Text: "hello"}}}},
		Reasoning:    "minimal",
		SystemPrompt: "Be concise.",
	})
	var events []StreamEvent
	for event := range stream.Events() {
		events = append(events, event)
	}
	message := stream.Result()
	if message.StopReason != StopReasonStop || message.Text() != "Hello from Codex" || message.ResponseID != "resp_codex" {
		t.Fatalf("message = %#v", message)
	}
	if len(message.Content) != 1 || !strings.Contains(message.Content[0].(TextContent).Signature, `"phase":"final_answer"`) {
		t.Fatalf("content = %#v", message.Content)
	}
	if len(events) != 4 {
		t.Fatalf("events = %#v, want start + text start + delta + done", events)
	}

	headers := <-requestHeaders
	if headers.Get("Authorization") != "Bearer access-token" || headers.Get("chatgpt-account-id") != "account-1" {
		t.Fatalf("auth headers = %#v", headers)
	}
	if headers.Get("OpenAI-Beta") != "responses=experimental" || headers.Get("originator") != "kit" || headers.Get("User-Agent") != "droids/openai-codex" || headers.Get("X-OpenAI-Fedramp") != "true" {
		t.Fatalf("Codex headers = %#v", headers)
	}
	body := <-requestBody
	if body["model"] != "gpt-5.6-sol" || body["store"] != false || body["stream"] != true || body["instructions"] != "Be concise." {
		t.Fatalf("request controls = %#v", body)
	}
	if body["parallel_tool_calls"] != true || body["tool_choice"] != "auto" {
		t.Fatalf("Codex request controls = %#v", body)
	}
	if _, sent := body["max_output_tokens"]; sent {
		t.Fatalf("Codex request included unsupported max_output_tokens: %#v", body)
	}
	if body["text"].(map[string]any)["verbosity"] != "low" || body["reasoning"].(map[string]any)["effort"] != "low" {
		t.Fatalf("Codex request dialect = %#v", body)
	}
}

func TestOpenAICodexRejectsExplicitMaxTokens(t *testing.T) {
	providers, err := NewProviders(OpenAICodex{AccessSource: staticCodexAccess()})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := providers.Model("openai-codex/gpt-5.6-sol")
	stream := providers.Stream(context.Background(), model, Request{MaxTokens: 32})
	for range stream.Events() {
	}
	if got := stream.Result(); got.StopReason != StopReasonError || !strings.Contains(got.ErrorMessage, "does not support") {
		t.Fatalf("result = %#v", got)
	}
	if _, err := New(Options{Providers: providers, Model: "openai-codex/gpt-5.6-sol", MaxTokens: 32}); err == nil {
		t.Fatal("Droid accepted an unenforceable Codex MaxTokens limit")
	}
}

func TestOpenAICodexAcceptsResponseDoneDialect(t *testing.T) {
	requests := make(chan map[string]any, 1)
	server := newCodexResponsesServer(t, requests,
		`{"type":"response.done","sequence_number":1,"response":{"id":"resp_done","model":"gpt-5.6-sol","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"done","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
	)
	defer server.Close()
	providers, model := testOpenAICodexProvider(t, server)
	stream := providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	if got := stream.Result(); got.ResponseID != "resp_done" || got.Text() != "done" || got.StopReason != StopReasonStop {
		t.Fatalf("result = %#v", got)
	}
	<-requests
}

func TestOpenAICodexClassifiesNestedSSEError(t *testing.T) {
	requests := make(chan map[string]any, 1)
	server := newCodexResponsesServer(t, requests,
		`{"error":{"code":"usage_limit_reached","message":"subscription limit reached"}}`,
	)
	defer server.Close()
	providers, model := testOpenAICodexProvider(t, server)
	stream := providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	if got := stream.Result(); got.ErrorKind != ErrorUsageLimit || got.ErrorMessage != "subscription limit reached" {
		t.Fatalf("result = %#v", got)
	}
	<-requests
}

func TestOpenAICodexSendsExplicitNoneReasoning(t *testing.T) {
	model, _ := OpenAICodexModel("gpt-5.6-sol")
	params, err := buildOpenAICodexResponseParams(model, Request{Reasoning: "off"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatal(err)
	}
	reasoning, ok := body["reasoning"].(map[string]any)
	if !ok || reasoning["effort"] != "none" {
		t.Fatalf("reasoning = %#v", body["reasoning"])
	}
}

func TestOpenAICodexDoesNotRetryModelRequests(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"error":{"code":"server_error","message":"unavailable"}}`)
	}))
	defer server.Close()
	providers, err := NewProviders(OpenAICodex{
		AccessSource:     staticCodexAccess(),
		HTTPClient:       server.Client(),
		responsesBaseURL: server.URL + "/backend-api/codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := providers.Model("openai-codex/gpt-5.6-sol")
	stream := providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	if requests.Load() != 1 {
		t.Fatalf("model request count = %d, want 1", requests.Load())
	}
}

func TestOpenAICodexRetainsAndReplaysToolItemID(t *testing.T) {
	requests := make(chan map[string]any, 1)
	server := newCodexResponsesServer(t, requests,
		`{"type":"response.output_item.done","sequence_number":1,"output_index":0,"item":{"id":"fc_item_1","type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"x\"}","status":"completed"}}`,
		`{"type":"response.completed","sequence_number":2,"response":{"id":"resp_tool","model":"gpt-5.6-sol","status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
	)
	defer server.Close()
	providers, model := testOpenAICodexProvider(t, server)
	stream := providers.Stream(context.Background(), model, Request{Messages: []Message{UserMessage{Content: []Content{TextContent{Text: "lookup"}}}}})
	for range stream.Events() {
	}
	message := stream.Result()
	calls := message.ToolCalls()
	if len(calls) != 1 || calls[0].Signature != "fc_item_1" {
		t.Fatalf("calls = %#v", calls)
	}
	input, err := toOpenAIInputForProvider([]Message{message}, "openai-codex")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(replayed), `"id":"fc_item_1"`) {
		t.Fatalf("replayed input = %s", replayed)
	}
	<-requests
}

func TestOpenAIReplayDropsOpaqueSignaturesAcrossModels(t *testing.T) {
	message := AssistantMessage{
		Provider: "openai-codex", Model: "gpt-5.6-sol", StopReason: StopReasonToolUse,
		Content: []Content{
			ThinkingContent{Thinking: "reasoning", Signature: `{"id":"rs_1","type":"reasoning","encrypted_content":"secret"}`},
			TextContent{Text: "text", Signature: `{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"text","annotations":[]}]}`},
			ToolCall{ID: "call_1", Name: "lookup", Arguments: []byte(`{}`), Signature: "fc_item_1"},
		},
	}
	target, _ := OpenAICodexModel("gpt-5.4")
	input, err := toOpenAIInputForModel([]Message{message}, target)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	body := string(encoded)
	if strings.Contains(body, "rs_1") || strings.Contains(body, "msg_1") || strings.Contains(body, "fc_item_1") {
		t.Fatalf("cross-model replay retained opaque signatures: %s", body)
	}
	if !strings.Contains(body, `"content":"text"`) || !strings.Contains(body, `"call_id":"call_1"`) {
		t.Fatalf("cross-model replay dropped neutral content: %s", body)
	}
}

func TestOpenAICodexAccessSourceRunsForEveryCall(t *testing.T) {
	requests := make(chan map[string]any, 2)
	server := newCodexResponsesServer(t, requests,
		`{"type":"response.completed","sequence_number":1,"response":{"id":"resp","model":"gpt-5.6-sol","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
	)
	defer server.Close()
	var calls atomic.Int32
	providers, err := NewProviders(OpenAICodex{
		AccessSource: OpenAICodexAccessSourceFunc(func(context.Context) (OpenAICodexAccess, error) {
			calls.Add(1)
			return OpenAICodexAccess{AccessToken: "token", AccountID: "account"}, nil
		}),
		HTTPClient:       server.Client(),
		responsesBaseURL: server.URL + "/backend-api/codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := providers.Model("openai-codex/gpt-5.6-sol")
	for range 2 {
		stream := providers.Stream(context.Background(), model, Request{})
		for range stream.Events() {
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("access calls = %d", calls.Load())
	}
}

func TestOpenAICodexRejectsRedirects(t *testing.T) {
	var leaked atomic.Bool
	attacker := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		leaked.Store(true)
	}))
	defer attacker.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		http.Redirect(w, request, attacker.URL, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	providers, err := NewProviders(OpenAICodex{
		AccessSource:     staticCodexAccess(),
		HTTPClient:       redirector.Client(),
		responsesBaseURL: redirector.URL + "/backend-api/codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := providers.Model("openai-codex/gpt-5.6-sol")
	stream := providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	if leaked.Load() {
		t.Fatal("Codex bearer credential followed a redirect")
	}
	if stream.Result().StopReason != StopReasonError {
		t.Fatalf("result = %#v", stream.Result())
	}
}

func TestOpenAICodexClassifiesFailures(t *testing.T) {
	tests := []struct {
		status  int
		code    string
		message string
		want    ErrorKind
	}{
		{http.StatusUnauthorized, "", "unauthorized", ErrorAuthentication},
		{http.StatusForbidden, "", "workspace unavailable", ErrorEntitlement},
		{http.StatusTooManyRequests, "usage_limit_reached", "limit", ErrorUsageLimit},
		{http.StatusTooManyRequests, "rate_limit_exceeded", "slow down", ErrorRateLimit},
		{http.StatusServiceUnavailable, "server_error", "unavailable", ErrorTransport},
	}
	for _, tt := range tests {
		if got := classifyOpenAICodexError(tt.status, tt.code, tt.message); got != tt.want {
			t.Errorf("classify(%d, %q, %q) = %q, want %q", tt.status, tt.code, tt.message, got, tt.want)
		}
	}
}

func TestOpenAICodexValidatesCredentialsAndContent(t *testing.T) {
	if _, err := NewProviders(OpenAICodex{}); err == nil {
		t.Fatal("missing access source was accepted")
	}
	var nilSource OpenAICodexAccessSourceFunc
	if _, err := NewProviders(OpenAICodex{AccessSource: nilSource}); err == nil {
		t.Fatal("typed-nil access source was accepted")
	}
	if _, err := NewProviders(OpenAICodex{AccessSource: staticCodexAccess(), Originator: "bad\nvalue"}); err == nil {
		t.Fatal("invalid originator was accepted")
	}

	providers, err := NewProviders(OpenAICodex{AccessSource: OpenAICodexAccessSourceFunc(func(context.Context) (OpenAICodexAccess, error) {
		return OpenAICodexAccess{AccessToken: "expired", AccountID: "account", ExpiresAt: time.Now()}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := providers.Model("openai-codex/gpt-5.6-sol")
	stream := providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	if got := stream.Result(); got.ErrorKind != ErrorAuthentication {
		t.Fatalf("expired credential result = %#v", got)
	}

	claims, _ := json.Marshal(map[string]any{
		"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "claimed-account"},
	})
	jwt := "header." + base64.RawURLEncoding.EncodeToString(claims) + ".signature"
	if err := validateOpenAICodexAccess(OpenAICodexAccess{AccessToken: jwt, AccountID: "different-account"}, time.Now()); err == nil || !strings.Contains(err.Error(), "do not match") {
		t.Fatalf("account mismatch error = %v", err)
	}

	if err := validateOpenAICodexContent(model, []Message{UserMessage{Content: []Content{NewFileData("doc.pdf", "application/pdf", []byte("pdf"))}}}); err == nil {
		t.Fatal("non-image file was accepted")
	}
	spark, _ := OpenAICodexModel("gpt-5.3-codex-spark")
	if err := validateOpenAICodexContent(spark, []Message{UserMessage{Content: []Content{NewImageData("image/png", []byte("image"))}}}); err == nil {
		t.Fatal("image was accepted by text-only model")
	}
}

func TestOpenAICodexRedactsUnknownAccessSourceErrors(t *testing.T) {
	providers, err := NewProviders(OpenAICodex{AccessSource: OpenAICodexAccessSourceFunc(func(context.Context) (OpenAICodexAccess, error) {
		return OpenAICodexAccess{}, fmt.Errorf("store failed while reading secret-token")
	})})
	if err != nil {
		t.Fatal(err)
	}
	model, _ := providers.Model("openai-codex/gpt-5.6-sol")
	stream := providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	got := stream.Result()
	if got.ErrorKind != ErrorTransport || strings.Contains(got.ErrorMessage, "secret-token") {
		t.Fatalf("result = %#v", got)
	}

	providers, err = NewProviders(OpenAICodex{AccessSource: OpenAICodexAccessSourceFunc(func(context.Context) (OpenAICodexAccess, error) {
		return OpenAICodexAccess{}, &OpenAICodexAccessError{
			Kind: ErrorAuthentication, PublicMessage: "Log in to OpenAI Codex",
		}
	})})
	if err != nil {
		t.Fatal(err)
	}
	model, _ = providers.Model("openai-codex/gpt-5.6-sol")
	stream = providers.Stream(context.Background(), model, Request{})
	for range stream.Events() {
	}
	if got := stream.Result(); got.ErrorKind != ErrorAuthentication || got.ErrorMessage != "Log in to OpenAI Codex" {
		t.Fatalf("typed source result = %#v", got)
	}
}

func staticCodexAccess() OpenAICodexAccessSource {
	return OpenAICodexAccessSourceFunc(func(context.Context) (OpenAICodexAccess, error) {
		return OpenAICodexAccess{
			AccessToken: "access-token",
			AccountID:   "account-1",
			ExpiresAt:   time.Now().Add(time.Hour),
		}, nil
	})
}

func testOpenAICodexProvider(t *testing.T, server *httptest.Server) (Providers, Model) {
	t.Helper()
	providers, err := NewProviders(OpenAICodex{
		AccessSource:     staticCodexAccess(),
		HTTPClient:       server.Client(),
		responsesBaseURL: server.URL + "/backend-api/codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	model, ok := providers.Model("openai-codex/gpt-5.6-sol")
	if !ok {
		t.Fatal("Codex test model did not resolve")
	}
	return providers, model
}

func newCodexResponsesServer(t *testing.T, requests chan<- map[string]any, events ...string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/backend-api/codex/responses" {
			t.Errorf("request = %s %s, want POST /backend-api/codex/responses", request.Method, request.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer request.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		requests <- body
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}
