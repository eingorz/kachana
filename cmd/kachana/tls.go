package main

import (
	"crypto/tls"
	"log"
	"net/http"
	"path/filepath"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/ops"
)

// certsDir holds the certificate and the account key inside the data directory.
const certsDir = "certs"

type certificates struct {
	*autocert.Manager
	host string
	log  *log.Logger
	t    func(string, ...any) string
}

func newCertificates(cfg *config.Config, lg *log.Logger, t func(string, ...any) string) *certificates {
	host := cfg.PublicURL.Hostname()
	m := &autocert.Manager{
		Prompt: autocert.AcceptTOS,
		Cache:  autocert.DirCache(filepath.Join(cfg.DataDir, certsDir)),
		// Anybody can point a domain here; certificates are asked for only one.
		HostPolicy: autocert.HostWhitelist(host),
	}
	if cfg.ACMEURL != "" {
		m.Client = &acme.Client{DirectoryURL: cfg.ACMEURL}
	}
	return &certificates{m, host, lg, t}
}

// obtain gets the certificate right after the start instead of with the first
// visitor, so that the log says at once when something is wrong. When it
// fails, the next visitor makes the server try again.
func (c *certificates) obtain() {
	_, err := c.GetCertificate(&tls.ClientHelloInfo{
		ServerName:       c.host,
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
		SupportedCurves:  []tls.CurveID{tls.CurveP256},
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	})
	if err != nil {
		c.log.Print(c.t("cli.tls_failed", c.host, err))
		return
	}
	c.log.Print(c.t("cli.tls_ready", c.host))
}

// plainHandler is all there is on port 80 besides the ACME challenge. The
// redirect always leads to the public URL, whatever host was asked for.
func plainHandler(cfg *config.Config, health http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET "+ops.HealthPath, health)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Use HTTPS", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, cfg.Link(r.URL.RequestURI()), http.StatusFound)
	})
	return mux
}
