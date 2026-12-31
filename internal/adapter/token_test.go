package adapter_test

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattjoyce/anam-mcp/internal/anam"
)

// A client whose token the daemon refuses says so to whoever asked to know, once
// per refusal; a token it accepts says nothing.
func TestTokenRefused(t *testing.T) {
	d := startDaemon(t, bpSource, []string{bpType})
	wrong := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(wrong, []byte("not-the-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, tokenFile string
		want            int
	}{{"refused", wrong, 1}, {"accepted", d.TokenFile, 0}} {
		t.Run(c.name, func(t *testing.T) {
			client, err := anam.New(d.URL, c.tokenFile, 10*time.Second, 5*time.Second, 64<<20)
			if err != nil {
				t.Fatal(err)
			}
			var told atomic.Int32
			client.OnTokenRefused(func() { told.Add(1) })
			_, err = client.Status(t.Context())
			var ae *anam.Error
			if c.want > 0 && (!errors.As(err, &ae) || ae.Status != http.StatusUnauthorized) {
				t.Fatalf("status with a wrong token: %v, want a 401", err)
			}
			if c.want == 0 && err != nil {
				t.Fatal(err)
			}
			if got := told.Load(); int(got) != c.want {
				t.Errorf("told %d times, want %d", got, c.want)
			}
		})
	}
}
