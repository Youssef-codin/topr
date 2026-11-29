package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	keyMaxAge    = 10 * time.Minute
	keyCooldown  = 30 * time.Second
	fetchTimeout = 5 * time.Second
)

// keyCache holds identity's signing keys in memory. Refreshes happen during a
// request, because Lambda freezes background work. If one fails, the last good
// keys stay in use.
type keyCache struct {
	url    string
	client *http.Client
	now    func() time.Time

	mu          sync.Mutex
	keys        map[string]ed25519.PublicKey
	fetchedAt   time.Time
	attemptedAt time.Time
}

func newKeyCache(url string) *keyCache {
	return &keyCache{url: url, client: &http.Client{Timeout: fetchTimeout}, now: time.Now}
}

func (c *keyCache) get(ctx context.Context, kid string) (ed25519.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cooling := c.now().Sub(c.attemptedAt) < keyCooldown
	_, known := c.keys[kid]
	stale := c.now().Sub(c.fetchedAt) >= keyMaxAge
	// An unknown kid may be a newly rotated key. The cooldown stops made-up ids
	// from turning into a stream of requests to identity.
	if c.keys == nil || (!cooling && (stale || !known)) {
		c.attemptedAt = c.now()
		keys, err := c.fetch(ctx)
		if err != nil {
			slog.ErrorContext(ctx, "fetching signing keys", "error", err)
		} else {
			c.keys, c.fetchedAt = keys, c.attemptedAt
		}
	}

	if c.keys == nil {
		return nil, ErrKeysUnavailable
	}
	key, ok := c.keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown key id %q", kid)
	}
	return key, nil
}

func (c *keyCache) fetch(ctx context.Context) (map[string]ed25519.PublicKey, error) {
	// A caller giving up must not fail the refresh for everyone after it.
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, c.url, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}

	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			Crv string `json:"crv"`
			X   string `json:"x"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	keys := make(map[string]ed25519.PublicKey)
	for _, k := range set.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" {
			continue
		}
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		// ed25519.Verify panics on a key of the wrong size.
		if err != nil || len(x) != ed25519.PublicKeySize {
			continue
		}
		keys[k.Kid] = ed25519.PublicKey(x)
	}
	if len(keys) == 0 {
		return nil, errors.New("no usable keys")
	}
	return keys, nil
}
