package collect

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var resolveFailRe = regexp.MustCompile(`(?i)temporary failure in name resolution|EAI_AGAIN|could not resolve host|no servers could be reached|name resolution failed|getaddrinfo\S* failed`)

var dnsRcodes = map[byte]string{0: "NOERROR", 1: "FORMERR", 2: "SERVFAIL", 3: "NXDOMAIN", 4: "NOTIMP", 5: "REFUSED"}

// dnsProbe asks server for the root zone's NS records (". NS", what dig .
// does): a neutral query that leaks nothing about this host. Any NOERROR
// answer means the resolver works. Two tries, 2s each.
func dnsProbe(ctx context.Context, server string) error {
	return dnsProbeAddr(ctx, net.JoinHostPort(server, "53"))
}

func dnsProbeAddr(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	var idb [2]byte
	_, _ = rand.Read(idb[:])
	q := append(idb[:], 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1) // RD, 1 question: . NS IN
	buf := make([]byte, 1500)
	var lastErr error
	for try := 0; try < 2; try++ {
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write(q); err != nil {
			return err
		}
		for {
			n, err := conn.Read(buf)
			if err != nil {
				lastErr = err
				break
			}
			if n < 12 || buf[0] != idb[0] || buf[1] != idb[1] || buf[2]&0x80 == 0 {
				continue // not our answer
			}
			rc := buf[3] & 0x0f
			if rc == 0 {
				return nil
			}
			name, ok := dnsRcodes[rc]
			if !ok {
				name = "rcode " + strconv.Itoa(int(rc))
			}
			return fmt.Errorf("answered %s", name)
		}
		var ne net.Error
		if !(errors.As(lastErr, &ne) && ne.Timeout()) {
			break // refused etc.: retrying will not help
		}
	}
	var ne net.Error
	if errors.As(lastErr, &ne) && ne.Timeout() {
		return errors.New("no answer (timed out after 2 tries of 2s)")
	}
	if lastErr != nil && strings.Contains(lastErr.Error(), "connection refused") {
		return errors.New("connection refused (nothing listens on port 53)")
	}
	return lastErr
}

// routes reads the IPv4 and IPv6 routing tables: whether there is a
// default route, and the directly reachable prefixes.
func routes(env *Env) (hasDefault bool, nets []*net.IPNet) {
	if b, err := env.Files.ReadFile("/proc/net/route"); err == nil {
		for i, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if i == 0 || len(f) < 8 {
				continue
			}
			flags, _ := strconv.ParseUint(f[3], 16, 32)
			if flags&1 == 0 { // RTF_UP
				continue
			}
			dst, mask := leIPv4(f[1]), leIPv4(f[7])
			if dst == nil || mask == nil {
				continue
			}
			if dst.Equal(net.IPv4zero) && f[0] != "lo" {
				hasDefault = true
			}
			nets = append(nets, &net.IPNet{IP: dst, Mask: net.IPMask(mask.To4())})
		}
	}
	if b, err := env.Files.ReadFile("/proc/net/ipv6_route"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Fields(l)
			if len(f) < 10 || f[9] == "lo" {
				continue
			}
			ip, err := hex.DecodeString(f[0])
			plen, err2 := strconv.ParseUint(f[1], 16, 8)
			if err != nil || err2 != nil || len(ip) != 16 {
				continue
			}
			if plen == 0 {
				hasDefault = true
			}
			nets = append(nets, &net.IPNet{IP: net.IP(ip), Mask: net.CIDRMask(int(plen), 128)})
		}
	}
	return hasDefault, nets
}

func leIPv4(h string) net.IP {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 4 {
		return nil
	}
	v := binary.LittleEndian.Uint32(b)
	return net.IPv4(byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// udpListening reports whether something listens on UDP port 53 at ip (or a wildcard).
func udpListening(env *Env, ip net.IP) bool {
	for _, s := range inetSockets(env, "udp", "udp6") {
		if s.localPort == 53 && (s.localIP.Equal(ip) || s.localIP.IsUnspecified()) {
			return true
		}
	}
	return false
}

type nsResult struct {
	server, status string // ok, failed, skipped
	detail         string
}

func collectDNS(ctx context.Context, env *Env) *Fact {
	f := newFact("dns")
	if env.DNSProbe == nil {
		return f.unavailable("DNS probing disabled")
	}
	fields := map[string]any{}
	var ev []Evidence
	b, err := env.Files.ReadFile("/etc/resolv.conf")
	var servers []string // as written, with any %zone (fe80::1%eth0): the probe needs it
	switch {
	case err == nil:
		for _, l := range strings.Split(string(b), "\n") {
			if fs := strings.Fields(l); len(fs) >= 2 && fs[0] == "nameserver" && net.ParseIP(stripZone(fs[1])) != nil {
				servers = append(servers, fs[1])
			}
		}
	case errors.Is(err, ErrPathNotAllowed):
		// onduty's own read policy, not a broken system: say what was not
		// checked rather than guess (the 127.0.0.1 fallback would be wrong).
		t, _ := env.Files.Readlink("/etc/resolv.conf")
		return f.unavailable("/etc/resolv.conf points to %s, outside the paths onduty reads; DNS not checked", t)
		ev = append(ev, Evidence{Source: "/etc/resolv.conf", Excerpt: strings.Join(lastLines(stripComments(string(b)), 10), "\n")})
	default:
		if t, lerr := env.Files.Readlink("/etc/resolv.conf"); lerr == nil && errors.Is(err, fs.ErrNotExist) {
			fields["resolv_conf_problem"] = "/etc/resolv.conf is a symlink to " + t + ", which does not exist"
		} else if lerr == nil {
			fields["resolv_conf_problem"] = "/etc/resolv.conf is a symlink to " + t + ", which could not be read: " + err.Error()
		} else {
			fields["resolv_conf_problem"] = "/etc/resolv.conf is missing or unreadable"
		}
		ev = append(ev, Evidence{Source: "/etc/resolv.conf", Excerpt: fields["resolv_conf_problem"].(string)})
	}
	if len(servers) == 0 {
		servers = []string{"127.0.0.1"} // what glibc uses without a nameserver line
		fields["no_nameserver"] = true
	}
	if len(servers) > 3 {
		servers = servers[:3] // glibc uses at most 3
	}

	hasDefault, nets := routes(env)
	results := make([]nsResult, len(servers))
	var wg sync.WaitGroup
	for i, s := range servers {
		ip := net.ParseIP(stripZone(s))
		results[i].server = s
		noListener := ip.IsLoopback() && !udpListening(env, ip)
		if noListener && env.Offline {
			if ip.Equal(dockerDNS) {
				results[i].status, results[i].detail = "skipped", "Docker's embedded DNS; not queried (--offline)"
			} else {
				results[i].status, results[i].detail = "failed", "nothing listens on "+net.JoinHostPort(s, "53")+" (local resolver not running)"
				fields["no_listener"] = s
			}
			continue
		}
		if noListener {
			// Usually nothing runs there, but a resolver behind a NAT rule
			// (Docker's 127.0.0.11 listens on a random port) has no :53
			// socket either: ask it before calling it dead.
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if err := env.DNSProbe(ctx, results[i].server); err != nil {
					results[i].status, results[i].detail = "failed", "nothing listens on "+net.JoinHostPort(results[i].server, "53")+" (local resolver not running): "+err.Error()
				} else {
					results[i].status, results[i].detail = "ok", "answered NOERROR"
				}
			}(i)
			continue
		}
		if env.Offline {
			results[i].status, results[i].detail = "skipped", "not queried (--offline)"
			fields["offline"] = true
			continue
		}
		if !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !hasDefault && !inNets(ip, nets) {
			results[i].status, results[i].detail = "skipped", "no route to it (the network is down, not DNS)"
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := env.DNSProbe(ctx, results[i].server); err != nil {
				results[i].status, results[i].detail = "failed", err.Error()
			} else {
				results[i].status, results[i].detail = "ok", "answered NOERROR"
			}
		}(i)
	}
	wg.Wait()
	for _, r := range results {
		if r.status == "failed" && strings.HasPrefix(r.detail, "nothing listens") {
			fields["no_listener"] = r.server
		}
	}
	if env.Offline {
		env.vis().limit("dns: nameservers were not queried (--offline); only local resolver problems (no resolv.conf, local resolver not running) are detected")
	}

	okN, failN, skipN := 0, 0, 0
	var lines []string
	firstErr := ""
	for _, r := range results {
		switch r.status {
		case "ok":
			okN++
		case "failed":
			failN++
			if firstErr == "" {
				firstErr = r.server + ": " + r.detail
			}
		default:
			skipN++
		}
		lines = append(lines, fmt.Sprintf("%-16s %s", r.server, r.detail))
	}
	fields["nameservers"] = strings.Join(servers, ", ")
	fields["ok_count"], fields["failed_count"], fields["skipped_count"] = okN, failN, skipN
	fields["first_error"] = firstErr
	ev = append(ev, Evidence{Source: "DNS query \". NS\" to each nameserver, UDP port 53  [like dig @server . NS]", Excerpt: strings.Join(lines, "\n")})

	scan := scanRecentLogs(env, appLogs(env), resolveFailRe, 256<<10)
	fields["log_hits"], fields["last_hit"] = scan.count, scan.last
	ev = append(ev, scan.evidence...)
	f.add(fields, ev...)
	return f
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if ones, _ := n.Mask.Size(); ones > 0 && n.Contains(ip) {
			return true
		}
	}
	return false
}

func stripComments(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" && t[0] != '#' && t[0] != ';' {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

// dockerDNS is Docker's embedded resolver on user-defined networks.
var dockerDNS = net.ParseIP("127.0.0.11")

// stripZone drops an IPv6 zone ("fe80::1%eth0" -> "fe80::1").
func stripZone(s string) string { return strings.SplitN(s, "%", 2)[0] }
