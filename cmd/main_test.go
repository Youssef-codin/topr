package main

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func event(method, path string) events.LambdaFunctionURLRequest {
	e := events.LambdaFunctionURLRequest{RawPath: path, Headers: map[string]string{}}
	e.RequestContext.HTTP.Method = method
	return e
}

func TestFunctionURL(t *testing.T) {
	payload := []byte("{\"a\": 1}\n\x00\xff")
	handler := functionURL(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, payload, got)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "//transfers/a b", r.URL.Path)
		assert.Equal(t, []string{"1", "2"}, r.URL.Query()["x"])
		assert.Equal(t, "usr_1", r.Header.Get("X-User-Id"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":"no"}`))
	}))

	e := event(http.MethodPost, "//transfers/a%20b")
	e.RawQueryString = "x=1&x=2"
	e.Headers["x-user-id"] = "usr_1"
	e.Body, e.IsBase64Encoded = base64.StdEncoding.EncodeToString(payload), true

	res, err := handler(context.Background(), e)
	require.NoError(t, err)
	assert.Equal(t, http.StatusConflict, res.StatusCode)
	assert.Equal(t, "application/json", res.Headers["Content-Type"])
	body, err := base64.StdEncoding.DecodeString(res.Body)
	require.NoError(t, err)
	assert.Equal(t, `{"error":"no"}`, string(body))
}

func TestWebhookLambdaServesOnlyTheWebhook(t *testing.T) {
	handler := newApp(nil, config{}).webhook()
	serve := func(method, path string) int {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}

	assert.Equal(t, http.StatusBadRequest, serve(http.MethodPost, webhookPath), "unsigned")
	assert.Equal(t, http.StatusMethodNotAllowed, serve(http.MethodGet, webhookPath))
	for _, path := range []string{"/", "/healthx", "/accounts", "/transfers"} {
		assert.Equal(t, http.StatusNotFound, serve(http.MethodPost, path), path)
	}
}

func TestLocalServerIsLoopbackOnly(t *testing.T) {
	host, port, err := net.SplitHostPort(localServer("3000", nil).Addr)
	require.NoError(t, err)
	assert.True(t, net.ParseIP(host).IsLoopback(), host)
	assert.Equal(t, "3000", port)
}

func TestLoadConfig(t *testing.T) {
	load := func(role string, set ...string) error {
		vars := map[string]string{}
		for _, name := range set {
			vars[name] = "x"
		}
		_, err := loadConfig(role, func(name string) string { return vars[name] })
		return err
	}

	assert.NoError(t, load(roleAPI, "DB_URL", "STRIPE_SECRET_KEY"))
	assert.NoError(t, load(roleWebhook, "DB_URL", "STRIPE_WEBHOOK_SECRET"))
	assert.NoError(t, load(roleScheduler, "GOOSE_DBSTRING"))
	assert.ErrorContains(t, load(roleWebhook, "DB_URL"), "STRIPE_WEBHOOK_SECRET")
	assert.ErrorContains(t, load(roleAPI, "DB_URL"), "STRIPE_SECRET_KEY")
	assert.ErrorContains(t, load(roleScheduler), "DB_URL")
	for _, role := range []string{"", "API", "all"} {
		assert.ErrorContains(t, load(role, "DB_URL"), "TOPR_ROLE")
	}
}
