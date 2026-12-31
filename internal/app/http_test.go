package app_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mattjoyce/anam-mcp/internal/app"
)

// These tests need no daemon: the gate in front of the MCP server answers before
// any tool is called, so an empty server stands behind it.

// certs serves an Access team domain's keys with keys, or stands in for a certs
// endpoint that fails (status 500) or never answers (hang).
type certs struct {
	key    *rsa.PrivateKey
	status int
	hang   bool
}

func (c certs) serve(t *testing.T) string {
	t.Helper()
	jwks, _ := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
		"n": b64(c.key.N.Bytes()), "e": b64(big.NewInt(int64(c.key.E)).Bytes()),
	}}})
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case c.hang:
			select {
			case <-done:
			case <-r.Context().Done():
			}
		case c.status != 0:
			http.Error(w, "down", c.status)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(jwks)
		}
	}))
	t.Cleanup(func() { close(done); srv.Close() })
	return srv.URL
}

// sign makes an RS256 JWT with kid k1, as Access signs them.
func sign(t *testing.T, key *rsa.PrivateKey, iss, aud string, exp time.Time) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": iss, "aud": []string{aud}, "sub": "person",
		"iat": time.Now().Unix(), "exp": exp.Unix()})
	unsigned := b64(header) + "." + b64(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + b64(sig)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// post sends a tools/list through the gate at team with jwt and answers the
// response.
func post(t *testing.T, team, jwt string, keyFetch time.Duration) *http.Response {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "gate-test", Version: "0"}, nil)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := app.HTTPHandler(t.Context(), server, app.Access{TeamDomain: team, AUD: "aud-tag"}, keyFetch, log)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, app.MCPPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-11-25")
	if jwt != "" {
		req.Header.Set(app.AccessHeader, jwt)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Result()
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// The gate refuses what Access did not sign for this application (401) and serves
// what it did.
func TestHTTPHandlerGate(t *testing.T) {
	key, other := newKey(t), newKey(t)
	team := certs{key: key}.serve(t)
	hour := time.Now().Add(time.Hour)
	cases := []struct {
		name, jwt string
		want      int
	}{
		{"no jwt", "", http.StatusUnauthorized},
		{"other application", sign(t, key, team, "other-aud", hour), http.StatusUnauthorized},
		{"other issuer", sign(t, key, "https://other.cloudflareaccess.com", "aud-tag", hour), http.StatusUnauthorized},
		{"other key", sign(t, other, team, "aud-tag", hour), http.StatusUnauthorized},
		{"expired", sign(t, key, team, "aud-tag", time.Now().Add(-time.Minute)), http.StatusUnauthorized},
		{"not a jwt", "oauth:opaque", http.StatusUnauthorized},
		{"through access", sign(t, key, team, "aud-tag", hour), http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := post(t, team, c.jwt, app.DefaultKeyFetchTimeout)
			_ = resp.Body.Close()
			if resp.StatusCode != c.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, c.want)
			}
		})
	}
}

// When the keys cannot be fetched, a request is refused as unavailable (503, with
// Retry-After), not as unauthorised, and a certs endpoint that never answers holds
// it no longer than the key fetch bound.
func TestHTTPHandlerKeysUnreachable(t *testing.T) {
	key := newKey(t)
	for _, c := range []struct {
		name string
		c    certs
	}{{"failing", certs{key: key, status: http.StatusInternalServerError}}, {"hung", certs{key: key, hang: true}}} {
		t.Run(c.name, func(t *testing.T) {
			team := c.c.serve(t)
			start := time.Now()
			resp := post(t, team, sign(t, key, team, "aud-tag", time.Now().Add(time.Hour)), time.Second)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" {
				t.Errorf("status = %d, Retry-After %q, want 503 and 1", resp.StatusCode, resp.Header.Get("Retry-After"))
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %s, want the 1s key fetch bound to end it", took)
			}
		})
	}
}
