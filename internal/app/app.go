// Package app runs the adapter: configuration from the environment, the daemon
// client, the MCP server on stdio. stdout carries protocol traffic only; everything
// said about the run goes to stderr.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mattjoyce/anam-mcp/internal/adapter"
	"github.com/mattjoyce/anam-mcp/internal/anam"
)

// The environment the adapter reads. ANAM_SERVER and ANAM_TOKEN_FILE are the
// variables the anam CLI reads too, so one shell serves both. The names are not
// configurable; they are how configuration is found.
const (
	envPrefix    = "ANAM_"
	EnvServer    = envPrefix + "SERVER"
	EnvTokenFile = envPrefix + "TOKEN_FILE"
	EnvZone      = envPrefix + "ZONE"
	EnvTimeout   = envPrefix + "MCP_TIMEOUT"
	EnvMargin    = envPrefix + "MCP_NETWORK_MARGIN"
	EnvMaxBody   = envPrefix + "MCP_MAX_RESPONSE_BYTES"
	// EnvNoteTokenFile names the token of the importer the person's words and
	// facts are admitted as (source conversation). Set, the adapter offers
	// save_note and save_fact; unset, it writes nothing (anam cards 157, 177).
	EnvNoteTokenFile = envPrefix + "MCP_NOTE_TOKEN_FILE"
	// EnvHTTPAddr is the address to serve MCP over HTTP on, such as
	// 127.0.0.1:8790. Unset, the adapter speaks stdio. Set, it answers only
	// requests Cloudflare Access let through, so the two Access variables are
	// required with it.
	EnvHTTPAddr = envPrefix + "MCP_HTTP_ADDR"
	// EnvAccessTeamDomain is the Access team domain that signs the JWT, such as
	// https://example.cloudflareaccess.com.
	EnvAccessTeamDomain = envPrefix + "MCP_ACCESS_TEAM_DOMAIN"
	// EnvAccessAUD is the AUD tag of the Access application fronting the adapter.
	EnvAccessAUD = envPrefix + "MCP_ACCESS_AUD"
	// EnvKeyFetchTimeout bounds one fetch of the Access signing keys.
	EnvKeyFetchTimeout = envPrefix + "MCP_KEY_FETCH_TIMEOUT"
	// EnvPublicURL is the daemon's address as the person's browser reaches it, the
	// base of the pages a saved selection links to.
	EnvPublicURL = envPrefix + "MCP_PUBLIC_URL"
)

// The opinionated defaults. Each is a config key; see AGENTS.md and anam card 151.
const (
	// DefaultTimeout bounds each call on the daemon when ANAM_MCP_TIMEOUT is unset.
	DefaultTimeout = 30 * time.Second
	// DefaultMargin is the time allowed beyond the daemon's deadline for its answer
	// to travel, when ANAM_MCP_NETWORK_MARGIN is unset. A daemon across a slow link
	// may want more.
	DefaultMargin = 5 * time.Second
	// DefaultMaxBody bounds what the adapter reads of one answer when
	// ANAM_MCP_MAX_RESPONSE_BYTES is unset: 64 MiB, the anam CLI's own bound. The
	// daemon's max_read_bytes refuses a read far smaller than this first.
	DefaultMaxBody = 64 << 20
	// DefaultKeyFetchTimeout bounds one fetch of the Access signing keys when
	// ANAM_MCP_KEY_FETCH_TIMEOUT is unset. go-oidc fetches with no deadline of its
	// own, so without a bound one certs endpoint that never answers would hold every
	// request behind it. Ten seconds is ample for one small document from
	// Cloudflare's edge.
	DefaultKeyFetchTimeout = 10 * time.Second
	// MinKeyFetchTimeout and MaxKeyFetchTimeout bound ANAM_MCP_KEY_FETCH_TIMEOUT. A
	// request waits on the fetch, so the upper bound keeps it under the tool's
	// own scale.
	MinKeyFetchTimeout = time.Second
	MaxKeyFetchTimeout = time.Minute
)

// Config is one run's configuration, resolved and checked.
type Config struct {
	Server    string
	TokenFile string
	// NoteTokenFile is the conversation importer's token; empty, no note is saved.
	NoteTokenFile string
	Zone          *time.Location
	Timeout       time.Duration
	Margin        time.Duration
	MaxBody       int64
	// HTTPAddr is where to serve HTTP; empty, the adapter speaks stdio.
	HTTPAddr string
	// Access fronts the HTTP server; set whenever HTTPAddr is.
	Access Access
	// KeyFetchTimeout bounds one fetch of Access's signing keys.
	KeyFetchTimeout time.Duration
	// PublicURL is the base of the person's pages a selection links to; empty,
	// Server on stdio and no links over HTTP.
	PublicURL string
}

// ConfigFromEnv reads the configuration from the environment and refuses to start
// without the server or a zone it can resolve. The zone must be named: a bare date
// in a read is a day in it, and guessing one would misplace facts.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{Server: getenv(EnvServer), TokenFile: getenv(EnvTokenFile), NoteTokenFile: getenv(EnvNoteTokenFile), Timeout: DefaultTimeout, Margin: DefaultMargin, MaxBody: DefaultMaxBody, KeyFetchTimeout: DefaultKeyFetchTimeout}
	if c.Server == "" {
		return Config{}, fmt.Errorf("%s is not set: the daemon's base URL, such as http://127.0.0.1:8787", EnvServer)
	}
	zone := getenv(EnvZone)
	if zone == "" || zone == "Local" {
		return Config{}, fmt.Errorf("%s is not set: an IANA zone name such as Australia/Sydney, the one bare dates are read in", EnvZone)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return Config{}, fmt.Errorf("%s=%q: %w", EnvZone, zone, err)
	}
	c.Zone = loc
	if v := getenv(EnvTimeout); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("%s=%q: want a positive duration such as 30s", EnvTimeout, v)
		}
		c.Timeout = d
	}
	if v := getenv(EnvMargin); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			return Config{}, fmt.Errorf("%s=%q: want zero or a positive duration such as 5s", EnvMargin, v)
		}
		c.Margin = d
	}
	if v := getenv(EnvMaxBody); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1<<10 || n > 1<<30 {
			return Config{}, fmt.Errorf("%s=%q: want a number of bytes from 1024 to 1073741824", EnvMaxBody, v)
		}
		c.MaxBody = n
	}
	if v := getenv(EnvPublicURL); v != "" {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
			return Config{}, fmt.Errorf("%s=%q: want the daemon's address as a browser reaches it, such as https://anam.example.com", EnvPublicURL, v)
		}
		c.PublicURL = strings.TrimRight(v, "/")
	}
	if err := c.httpFromEnv(getenv); err != nil {
		return Config{}, err
	}
	return c, nil
}

// httpFromEnv reads the HTTP address and the Access application in front of it.
// There is no HTTP without Access: the record is a person's own, and an address
// that answered without it would answer anyone who reached it.
func (c *Config) httpFromEnv(getenv func(string) string) error {
	c.HTTPAddr = getenv(EnvHTTPAddr)
	team, aud := getenv(EnvAccessTeamDomain), getenv(EnvAccessAUD)
	keyFetch := getenv(EnvKeyFetchTimeout)
	if c.HTTPAddr == "" {
		if team != "" || aud != "" || keyFetch != "" {
			return fmt.Errorf("%s, %s and %s apply only to HTTP: set %s too, or unset them", EnvAccessTeamDomain, EnvAccessAUD, EnvKeyFetchTimeout, EnvHTTPAddr)
		}
		return nil
	}
	if keyFetch != "" {
		d, err := time.ParseDuration(keyFetch)
		if err != nil || d < MinKeyFetchTimeout || d > MaxKeyFetchTimeout {
			return fmt.Errorf("%s=%q: want a duration from %s to %s, such as 10s", EnvKeyFetchTimeout, keyFetch, MinKeyFetchTimeout, MaxKeyFetchTimeout)
		}
		c.KeyFetchTimeout = d
	}
	if _, _, err := net.SplitHostPort(c.HTTPAddr); err != nil {
		return fmt.Errorf("%s=%q: want host:port such as 127.0.0.1:8790", EnvHTTPAddr, c.HTTPAddr)
	}
	u, err := url.Parse(team)
	if team == "" || err != nil || u.Scheme != "https" || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("%s=%q: HTTP needs the Access team domain, such as https://example.cloudflareaccess.com", EnvAccessTeamDomain, team)
	}
	if aud == "" {
		return fmt.Errorf("%s is not set: HTTP needs the AUD tag of the Access application in front of it", EnvAccessAUD)
	}
	c.Access = Access{TeamDomain: strings.TrimSuffix(team, "/"), AUD: aud}
	return nil
}

// Run serves the adapter until ctx ends: on stdio until the client closes the
// stream, or over HTTP behind Cloudflare Access when ANAM_MCP_HTTP_ADDR is set.
func Run(ctx context.Context, version string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	client, err := anam.New(cfg.Server, cfg.TokenFile, cfg.Timeout, cfg.Margin, cfg.MaxBody)
	if err != nil {
		return err
	}
	a := adapter.New(client, cfg.Zone, time.Now, version)
	var notes *anam.Client
	if cfg.NoteTokenFile != "" {
		notes, err = anam.New(cfg.Server, cfg.NoteTokenFile, cfg.Timeout, cfg.Margin, cfg.MaxBody)
		if err != nil {
			return fmt.Errorf("%s: %w", EnvNoteTokenFile, err)
		}
		a.WithNotes(notes)
	}
	if cfg.HTTPAddr != "" {
		return runHTTP(ctx, cfg, a, client, notes, version, log)
	}
	if cfg.PublicURL != "" {
		a.WithPages(cfg.PublicURL)
	}
	server := a.Server()
	log.Info("anam-mcp: serving on stdio", "server", cfg.Server, "zone", cfg.Zone.String(), "version", version,
		"notes", cfg.NoteTokenFile != "")
	err = server.Run(ctx, &mcp.StdioTransport{})
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("anam-mcp: %w", err)
	}
	return nil
}

// errTokenRefused ends an HTTP run whose daemon refused one of its tokens.
var errTokenRefused = errors.New("the daemon refused a token (401)")

// runHTTP serves the adapter over HTTP behind Access until ctx ends or the daemon
// refuses one of its tokens. Tokens are read once, at start, so a token rotated or
// revoked under a running adapter fails every call after it; rather than answer
// those failures until someone notices, the run drains and ends with an error, and
// the supervisor (Docker's restart policy) starts it again with the token files as
// they are now. Selections link to the person's pages only at ANAM_MCP_PUBLIC_URL:
// the daemon's own address is the adapter's, not one a remote person's browser
// reaches.
func runHTTP(ctx context.Context, cfg Config, a *adapter.Adapter, client, notes *anam.Client, version string, log *slog.Logger) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	refused := func(which string) func() {
		return func() {
			log.Error("anam-mcp: the daemon refused a token; stopping so the supervisor restarts with the token file as it is now", "token", which)
			stop(fmt.Errorf("%s: %w", which, errTokenRefused))
		}
	}
	client.OnTokenRefused(refused(EnvTokenFile))
	if notes != nil {
		notes.OnTokenRefused(refused(EnvNoteTokenFile))
	}
	a.WithPages(cfg.PublicURL)
	log.Info("anam-mcp: serving HTTP behind Cloudflare Access", "addr", cfg.HTTPAddr, "path", MCPPath,
		"access", cfg.Access.TeamDomain, "server", cfg.Server, "zone", cfg.Zone.String(), "version", version,
		"notes", notes != nil, "pages", cfg.PublicURL != "")
	err := serveHTTP(ctx, cfg.HTTPAddr, HTTPHandler(ctx, a.Server(), cfg.Access, cfg.KeyFetchTimeout, log), cfg.Timeout+cfg.Margin)
	if err != nil {
		return err
	}
	if cause := context.Cause(ctx); errors.Is(cause, errTokenRefused) {
		return fmt.Errorf("anam-mcp: %w", cause)
	}
	return nil
}
