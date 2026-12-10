package collect

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const routeHeader = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

func TestDNSDeadServer(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/etc/resolv.conf": "# generated\nnameserver 192.0.2.53\nnameserver 127.0.0.53\nsearch example.test\n",
		"/proc/net/route":  routeHeader + "eth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\t0\t0\t0\n",
		"/proc/net/udp":    "  sl  local_address rem_address   st\n",
		"/var/log/app.log": "2026-12-10 worker: curl: (6) Could not resolve host: api.example.test\n",
	}, nil)
	env.DNSProbe = func(_ context.Context, s string) error {
		if s == "192.0.2.53" {
			return errors.New("no answer (timed out after 2 tries of 2s)")
		}
		return errors.New("connection refused (nothing listens on port 53)")
	}
	f := collectDNS(context.Background(), env)
	r := f.Records[0].Fields
	if r["ok_count"] != 0 || r["failed_count"] != 2 || r["no_listener"] != "127.0.0.53" || r["log_hits"] != 1 {
		t.Fatalf("record: %v", r)
	}
	if !strings.Contains(r["first_error"].(string), "192.0.2.53: no answer") {
		t.Errorf("first_error: %v", r["first_error"])
	}
	if ev := f.Records[0].Evidence; len(ev) == 0 || ev[0].Source != "/etc/resolv.conf" || !strings.Contains(ev[0].Excerpt, "nameserver 192.0.2.53") {
		t.Errorf("resolv.conf is the first evidence: %+v", ev)
	}
}

func TestDNSNoRouteIsNotDNS(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/etc/resolv.conf": "nameserver 192.0.2.53\n",
		"/proc/net/route":  routeHeader, // no default route
	}, nil)
	env.DNSProbe = func(context.Context, string) error { t.Error("probed without a route"); return nil }
	r := collectDNS(context.Background(), env).Records[0].Fields
	if r["failed_count"] != 0 || r["skipped_count"] != 1 {
		t.Fatalf("record: %v", r)
	}
}

func TestDNSProbePacket(t *testing.T) {
	for rcode, wantErr := range map[byte]string{0: "", 2: "SERVFAIL"} {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Skip(err)
		}
		go func(rc byte) {
			buf := make([]byte, 512)
			n, addr, err := pc.ReadFrom(buf)
			if err != nil || n < 12 {
				return
			}
			buf[2] |= 0x80
			buf[3] = buf[3]&0xf0 | rc
			_, _ = pc.WriteTo(buf[:n], addr)
		}(rcode)
		err = dnsProbeAddr(context.Background(), pc.LocalAddr().String())
		pc.Close()
		if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
			t.Errorf("rcode %d: err = %v, want %q", rcode, err, wantErr)
		}
	}
}

func TestResolvConfThroughResolvedSymlink(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/run/systemd/resolve/stub-resolv.conf": "nameserver 127.0.0.53\n",
		"/proc/net/udp": "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n" +
			"  1: 3500007F:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000   991        0 100 2 0 0\n",
	}, nil)
	symlink(t, env.Files, "/etc/resolv.conf", "../run/systemd/resolve/stub-resolv.conf")
	env.DNSProbe = func(context.Context, string) error { return nil }
	r := collectDNS(context.Background(), env).Records[0].Fields
	if r["resolv_conf_problem"] != nil || r["nameservers"] != "127.0.0.53" || r["ok_count"] != 1 {
		t.Fatalf("record: %v", r)
	}
}

func TestDNSOffline(t *testing.T) {
	env := testEnv(t, map[string]string{
		"/etc/resolv.conf": "nameserver 192.0.2.53\nnameserver 127.0.0.53\n",
		"/proc/net/route":  "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\nnet0\t00000000\t0102A8C0\t0003\t0\t0\t0\t00000000\n",
	}, nil)
	env.Offline = true
	env.Vis = NewVisibility()
	probed := false
	env.DNSProbe = func(context.Context, string) error { probed = true; return nil }
	r := collectDNS(context.Background(), env).Records[0].Fields
	if probed {
		t.Fatal("--offline sent a DNS query")
	}
	// the remote server is skipped; the local one is still checked (nothing listens)
	if r["skipped_count"] != 1 || r["failed_count"] != 1 || r["no_listener"] != "127.0.0.53" {
		t.Errorf("record: %v", r)
	}
	if _, limits := env.Vis.Snapshot(); len(limits) != 1 {
		t.Errorf("limits: %v", limits)
	}
}

// TestDNSDockerEmbeddedResolver: Docker's 127.0.0.11 listens on a random
// port behind a NAT rule, so nothing shows on :53; it answers, so DNS works.
// With --offline it is not queried and not called dead.
func TestDNSDockerEmbeddedResolver(t *testing.T) {
	files := map[string]string{
		"/etc/resolv.conf": "nameserver 127.0.0.11\noptions ndots:0\n",
		"/proc/net/udp":    "  sl  local_address rem_address   st\n   0: 0B00007F:A1B2 00000000:0000 07\n", // 127.0.0.11:41394
	}
	env := testEnv(t, files, nil)
	env.DNSProbe = func(_ context.Context, s string) error { return nil }
	r := collectDNS(context.Background(), env).Records[0].Fields
	if r["ok_count"] != 1 || r["failed_count"] != 0 || r["no_listener"] != nil {
		t.Fatalf("record: %v", r)
	}
	env = testEnv(t, files, nil)
	env.Offline = true
	env.DNSProbe = func(context.Context, string) error { t.Error("probed with --offline"); return nil }
	r = collectDNS(context.Background(), env).Records[0].Fields
	if r["failed_count"] != 0 || r["skipped_count"] != 1 {
		t.Fatalf("offline record: %v", r)
	}
}

// TestDNSLinkLocalZoneKept: "nameserver fe80::1%eth0" must be queried with
// its zone, or the dial fails and a working resolver looks dead.
func TestDNSLinkLocalZoneKept(t *testing.T) {
	env := testEnv(t, map[string]string{"/etc/resolv.conf": "nameserver fe80::1%eth0\n"}, nil)
	var got string
	env.DNSProbe = func(_ context.Context, s string) error { got = s; return nil }
	r := collectDNS(context.Background(), env).Records[0].Fields
	if got != "fe80::1%eth0" || r["ok_count"] != 1 {
		t.Fatalf("probed %q, record %v", got, r)
	}
	if a := net.JoinHostPort(got, "53"); a != "[fe80::1%eth0]:53" {
		t.Errorf("dial address %s", a)
	}
}

// TestDNSResolvConfOutsideAllowList: a resolv.conf symlink to a target
// onduty does not read is "not checked", never "DNS broken".
func TestDNSResolvConfOutsideAllowList(t *testing.T) {
	env := testEnv(t, map[string]string{"/opt/net/resolv.conf": "nameserver 192.0.2.1\n", "/etc/hostname": "web1\n"}, nil)
	if err := os.Symlink("../opt/net/resolv.conf", filepath.Join(env.Files.Root, "etc/resolv.conf")); err != nil {
		t.Fatal(err)
	}
	env.DNSProbe = func(context.Context, string) error { t.Error("probed a guessed server"); return nil }
	f := collectDNS(context.Background(), env)
	if f.Status != StatusUnavailable || len(f.Records) != 0 || !strings.Contains(f.Note, "/opt/net/resolv.conf") {
		t.Fatalf("fact: %+v", f)
	}
	// openSUSE/SLES (netconfig) and WSL targets are read.
	for _, p := range []string{"/run/netconfig/resolv.conf", "/run/connman/resolv.conf", "/mnt/wsl/resolv.conf"} {
		if err := CheckPath(p, readPrefixes); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}
