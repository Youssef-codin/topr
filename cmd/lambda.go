package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/aws/aws-lambda-go/events"
)

// functionURL serves Lambda function URL events with an http.Handler.
func functionURL(h http.Handler) func(context.Context, events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
	return func(ctx context.Context, event events.LambdaFunctionURLRequest) (events.LambdaFunctionURLResponse, error) {
		r, err := toHTTPRequest(ctx, event)
		if err != nil {
			return events.LambdaFunctionURLResponse{}, err
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return toResponse(w), nil
	}
}

func toHTTPRequest(ctx context.Context, event events.LambdaFunctionURLRequest) (*http.Request, error) {
	// The webhook signature covers the exact bytes.
	body := []byte(event.Body)
	if event.IsBase64Encoded {
		decoded, err := base64.StdEncoding.DecodeString(event.Body)
		if err != nil {
			return nil, fmt.Errorf("decode body: %w", err)
		}
		body = decoded
	}

	// A fixed host, so a path starting "//" is not read as one.
	url := "http://lambda" + event.RawPath
	if event.RawQueryString != "" {
		url += "?" + event.RawQueryString
	}
	r, err := http.NewRequestWithContext(ctx, event.RequestContext.HTTP.Method, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	r.Host = event.RequestContext.DomainName
	for name, value := range event.Headers {
		r.Header.Set(name, value)
	}
	return r, nil
}

func toResponse(w *httptest.ResponseRecorder) events.LambdaFunctionURLResponse {
	res := w.Result()
	headers := make(map[string]string, len(res.Header))
	for name, values := range res.Header {
		headers[name] = strings.Join(values, ",")
	}
	return events.LambdaFunctionURLResponse{
		StatusCode:      res.StatusCode,
		Headers:         headers,
		Body:            base64.StdEncoding.EncodeToString(w.Body.Bytes()),
		IsBase64Encoded: true,
	}
}
