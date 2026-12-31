package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"
)

// HealthPath is where the server mounts HealthHandler.
const HealthPath = "/healthz"

// HealthHandler answers 200 when check passes. An updater asks for a specific
// version with ?version= and gets 409 from any other; the version itself is
// never given out, because the endpoint needs no login.
func HealthHandler(version string, check func(context.Context) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, text := http.StatusOK, "ok"
		if want := r.URL.Query().Get("version"); want != "" && want != version {
			status, text = http.StatusConflict, "other version"
		} else if check != nil && check(r.Context()) != nil {
			status, text = http.StatusServiceUnavailable, "error"
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		fmt.Fprintf(w, "{\"status\":%q}\n", text)
	})
}

// HealthURL is the address of the health endpoint for a server listening on
// addr:port, seen from the same machine.
func HealthURL(addr string, port int) string {
	if ip, err := netip.ParseAddr(addr); addr == "" || err == nil && ip.IsUnspecified() {
		addr = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(addr, strconv.Itoa(port)) + HealthPath
}

// Health says how to find out that the server works after a start.
type Health struct {
	URL string
	// Timeout is how long the start may take, 60 s by default.
	Timeout time.Duration
	// Settle is how long the server must stay up after the first good answer,
	// 3 s by default.
	Settle time.Duration
}

func (h Health) wait(ctx context.Context, version string) error {
	if h.Timeout == 0 {
		h.Timeout = time.Minute
	}
	if h.Settle == 0 {
		h.Settle = 3 * time.Second
	}
	u, err := url.Parse(h.URL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("bad health URL %q", h.URL)
	}
	if version != "" {
		u.RawQuery = url.Values{"version": {version}}.Encode()
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true}, // and no proxy from the environment
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ask := func() error {
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		if res.StatusCode != http.StatusOK {
			return errors.New(res.Status)
		}
		return nil
	}
	deadline := time.Now().Add(h.Timeout)
	var since time.Time
	for {
		err := ask()
		now := time.Now()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil && since.IsZero():
			since = now
		case err == nil && now.Sub(since) >= h.Settle:
			return nil
		case err != nil:
			since = time.Time{}
			if now.After(deadline) {
				return &Error{Key: "err.health", Args: []any{h.URL}, Err: err}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
