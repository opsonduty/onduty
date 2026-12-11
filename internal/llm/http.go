package llm

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Shared by every provider: one JSON POST, error decoding, and retries of
// transient failures. Plain net/http, no SDKs: keeps the binary small.

// APIError is a non-2xx answer from a provider's API.
type APIError struct {
	Provider string // anthropic, openai, ollama, ...
	KeyEnv   string // where the key comes from, for the 401 hint
	Status   int
	Type     string
	Message  string
}

func (e *APIError) Error() string {
	detail := ""
	if e.Message != "" {
		detail = ": " + e.Message
	}
	switch e.Status {
	case 401:
		hint := "check the API key"
		if e.KeyEnv != "" {
			hint = "check " + e.KeyEnv
		}
		return fmt.Sprintf("%s: invalid API key (%s)", e.Provider, hint)
	case 403:
		return fmt.Sprintf("%s: this API key may not use this model%s", e.Provider, detail)
	case 404:
		return fmt.Sprintf("%s: model not found (check --model / llm.model)%s", e.Provider, detail)
	case 429:
		return fmt.Sprintf("%s: rate limited, try again shortly", e.Provider)
	case 529:
		return fmt.Sprintf("%s: API overloaded, try again shortly", e.Provider)
	}
	typ := ""
	if e.Type != "" {
		typ = " " + e.Type
	}
	return fmt.Sprintf("%s: HTTP %d%s%s", e.Provider, e.Status, typ, detail)
}

func retryable(status int) bool {
	return status == 429 || status == 529 || status >= 500
}

// apiErrorBody covers Anthropic and OpenAI-style errors:
// {"error":{"type":..,"message":..,"code":..}}. Gemini's OpenAI endpoint
// wraps it in a list; Ollama sometimes sends {"error":"text"}.
func decodeAPIError(raw []byte) (typ, msg string) {
	type inner struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    any    `json:"code"`
		Status  string `json:"status"`
	}
	var obj struct {
		Error json.RawMessage `json:"error"`
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			raw = list[0]
		}
	}
	if json.Unmarshal(raw, &obj) != nil || len(obj.Error) == 0 {
		return "", ""
	}
	var s string
	if json.Unmarshal(obj.Error, &s) == nil {
		return "", s
	}
	var in inner
	_ = json.Unmarshal(obj.Error, &in)
	typ = in.Type
	if typ == "" {
		typ = in.Status
	}
	if typ == "" && in.Code != nil {
		typ = fmt.Sprint(in.Code)
	}
	return typ, in.Message
}

// postJSON sends body to url and returns the raw 2xx answer. A non-2xx
// answer is an *APIError; wait is the server's retry-after, if any.
func postJSON(ctx context.Context, client *http.Client, url string, hdr http.Header, body []byte, provider, keyEnv string) ([]byte, time.Duration, error) {
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	for k, vs := range hdr {
		for _, v := range vs {
			hreq.Header.Add(k, v)
		}
	}
	hreq.Header.Set("content-type", "application/json")
	hreq.Header.Set("user-agent", "onduty")

	hresp, err := client.Do(hreq)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", provider, err)
	}
	defer hresp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(hresp.Body, 8<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("%s: reading response: %w", provider, err)
	}
	if hresp.StatusCode/100 != 2 {
		typ, msg := decodeAPIError(raw)
		var wait time.Duration
		if s, err := strconv.Atoi(hresp.Header.Get("retry-after")); err == nil && s > 0 {
			wait = time.Duration(s) * time.Second
		}
		return nil, wait, &APIError{Provider: provider, KeyEnv: keyEnv, Status: hresp.StatusCode, Type: typ, Message: truncate(msg, 300)}
	}
	return raw, 0, nil
}

// withRetry runs once until it succeeds, retrying transient failures
// (429, 5xx, network errors other than certificate failures) with backoff.
func withRetry(ctx context.Context, maxRetries int, sleep func(context.Context, time.Duration) error, once func() (time.Duration, error)) error {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		wait, err := once()
		if err == nil {
			return nil
		}
		lastErr = err
		var apiErr *APIError
		transient := errors.As(err, &apiErr) && retryable(apiErr.Status) ||
			!errors.As(err, &apiErr) && ctx.Err() == nil && !isCertError(err) // network error
		if !transient || attempt == maxRetries {
			break
		}
		if wait == 0 {
			wait = time.Duration(1<<attempt) * time.Second
		}
		if err := sleep(ctx, min(wait, 20*time.Second)); err != nil {
			return err
		}
	}
	return lastErr
}

// isCertError reports TLS certificate failures: retrying cannot fix them.
func isCertError(err error) bool {
	var verr *tls.CertificateVerificationError
	var uerr x509.UnknownAuthorityError
	var herr x509.HostnameError
	var cerr x509.CertificateInvalidError
	return errors.As(err, &verr) || errors.As(err, &uerr) || errors.As(err, &herr) || errors.As(err, &cerr)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
