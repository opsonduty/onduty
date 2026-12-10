package collect

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	nginxCertRe  = regexp.MustCompile(`(?m)^\s*ssl_certificate\s+["']?([^;"'\s]+)["']?\s*;`)
	apacheCertRe = regexp.MustCompile(`(?mi)^\s*SSLCertificateFile\s+"?([^"\s]+)"?`)
)

// certRef is a certificate path and the config line that points at it.
type certRef struct{ path, from string }

// webConfigFiles lists nginx/apache config files under the usual locations.
func webConfigFiles(env *Env) []string {
	files := []string{"/etc/nginx/nginx.conf", "/etc/httpd/conf/httpd.conf"}
	for _, dir := range []string{
		"/etc/nginx/conf.d", "/etc/nginx/sites-enabled",
		"/etc/apache2/sites-enabled", "/etc/httpd/conf.d",
	} {
		ents, err := env.Files.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			files = append(files, dir+"/"+e.Name())
		}
	}
	return files
}

func findCertRefs(env *Env) []certRef {
	seen := map[string]bool{}
	var refs []certRef
	addRef := func(p, from string) {
		if strings.Contains(p, "$") || !filepath.IsAbs(p) || seen[p] {
			return
		}
		seen[p] = true
		refs = append(refs, certRef{p, from})
	}
	for _, cf := range webConfigFiles(env) {
		b, err := env.Files.ReadFile(cf)
		if err != nil {
			continue
		}
		for _, re := range []*regexp.Regexp{nginxCertRe, apacheCertRe} {
			for _, m := range re.FindAllStringSubmatch(string(b), -1) {
				addRef(m[1], fmt.Sprintf("%s: %s", cf, strings.TrimSpace(m[0])))
			}
		}
	}
	if ents, err := env.Files.ReadDir("/etc/letsencrypt/live"); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				addRef("/etc/letsencrypt/live/"+e.Name()+"/cert.pem", "certbot: /etc/letsencrypt/live/"+e.Name())
			}
		}
	}
	return refs
}

// firstCert parses the first CERTIFICATE block (the leaf in a fullchain).
// Any other PEM block (keys!) is skipped without being looked at.
func firstCert(b []byte) (*x509.Certificate, error) {
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			return nil, fmt.Errorf("no PEM certificate found")
		}
		if blk.Type == "CERTIFICATE" {
			return x509.ParseCertificate(blk.Bytes)
		}
	}
}

func collectCerts(_ context.Context, env *Env) *Fact {
	f := newFact("certs")
	refs := findCertRefs(env)
	if len(refs) == 0 {
		return f.unavailable("no TLS certificates referenced by nginx/apache/certbot config")
	}
	now := env.Now()
	type row struct {
		fields map[string]any
		ev     Evidence
		days   float64
	}
	var rows []row
	var problems []string
	for _, r := range refs {
		b, err := env.Files.ReadFile(r.path)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", r.path, err))
			continue
		}
		c, err := firstCert(b)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", r.path, err))
			continue
		}
		left := c.NotAfter.Sub(now).Hours() / 24
		names := c.DNSNames
		if len(names) == 0 && c.Subject.CommonName != "" {
			names = []string{c.Subject.CommonName}
		}
		rows = append(rows, row{
			fields: map[string]any{
				"path": r.path, "subject": c.Subject.CommonName, "names": strings.Join(names, ", "),
				"issuer": c.Issuer.CommonName, "not_after": c.NotAfter.UTC().Format(time.RFC3339),
				"not_after_date": c.NotAfter.UTC().Format("2006-01-02"),
				// Rounded like the evidence's %.1f, so the headline and the
				// evidence agree (2.99 days is "3 days", not "2 days").
				"days_left":     int(math.Round(left)),
				"expired":       left < 0,
				"self_signed":   c.Subject.String() == c.Issuer.String(),
				"referenced_by": r.from,
			},
			ev: Evidence{Source: r.path, Excerpt: fmt.Sprintf("subject=CN=%s\nissuer=CN=%s\nnotAfter=%s (%.1f days from now)\nreferenced by %s",
				c.Subject.CommonName, c.Issuer.CommonName, c.NotAfter.UTC().Format(time.RFC1123), left, r.from)},
			days: left,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].days < rows[j].days })
	for _, r := range rows {
		f.add(r.fields, r.ev)
	}
	if len(problems) > 0 {
		// Unchecked certificates must show in every output, or "no
		// finding" reads as "TLS is fine". A note on an ok fact is shown
		// nowhere, so: a visibility limit, and unavailable if none was read.
		f.Note = "could not read: " + strings.Join(problems, "; ")
		env.vis().limit(fmt.Sprintf("certs: %d certificate(s) not checked for expiry: %s", len(problems), truncate(strings.Join(problems, "; "), 400)))
		if len(rows) == 0 {
			return f.unavailable("%s", f.Note)
		}
	}
	return f
}
