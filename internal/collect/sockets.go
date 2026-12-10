package collect

import (
	"encoding/hex"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
)

// TCP states in /proc/net/tcp (include/net/tcp_states.h).
const (
	tcpEstablished = "01"
	tcpListen      = "0A"
)

// inetSock is one line of /proc/net/{tcp,tcp6,udp,udp6}.
type inetSock struct {
	proto      string // tcp, tcp6, udp, udp6
	localIP    net.IP
	localPort  int
	remoteIP   net.IP
	remotePort int
	state      string // hex, see tcp* constants
	inode      uint64
}

func (s inetSock) local() string {
	return net.JoinHostPort(s.localIP.String(), strconv.Itoa(s.localPort))
}

// parseHexAddr decodes "0100007F:0050" (IPv4) or the 32-hex-digit IPv6 form.
// The kernel prints each 32-bit word in host (little-endian) order.
func parseHexAddr(s string) (net.IP, int, bool) {
	h, p, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	b, err := hex.DecodeString(h)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil, 0, false
	}
	ip := make(net.IP, len(b))
	for w := 0; w < len(b); w += 4 {
		ip[w], ip[w+1], ip[w+2], ip[w+3] = b[w+3], b[w+2], b[w+1], b[w]
	}
	return ip, int(port), true
}

func parseProcNetInet(proto string, b []byte) []inetSock {
	var out []inetSock
	for i, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if i == 0 || len(f) < 10 {
			continue
		}
		lip, lport, ok1 := parseHexAddr(f[1])
		rip, rport, ok2 := parseHexAddr(f[2])
		if !ok1 || !ok2 {
			continue
		}
		out = append(out, inetSock{proto: proto, localIP: lip, localPort: lport, remoteIP: rip, remotePort: rport,
			state: strings.ToUpper(f[3]), inode: atou(f[9])})
	}
	return out
}

// inetSockets reads every TCP/UDP socket on the host (world-readable).
func inetSockets(env *Env, protos ...string) []inetSock {
	var out []inetSock
	for _, p := range protos {
		if b, err := env.Files.ReadFile("/proc/net/" + p); err == nil {
			out = append(out, parseProcNetInet(p, b)...)
		}
	}
	return out
}

// unixServerConns counts accepted connections on listening unix stream
// sockets whose path satisfies match, from /proc/net/unix alone (world
// readable, no fd access needed). An accepted socket carries its listener's
// path; client ends carry none. It returns the count per listening path.
func unixServerConns(env *Env, match func(path string) bool) map[string]int {
	out := map[string]int{}
	b, err := env.Files.ReadFile("/proc/net/unix")
	if err != nil {
		return out
	}
	type ent struct{ st, path string }
	var ents []ent
	for i, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if i == 0 || len(f) < 8 || f[4] != "0001" || !match(f[7]) {
			continue
		}
		ents = append(ents, ent{f[5], f[7]})
	}
	for _, e := range ents {
		if e.st == "01" { // listening
			if _, ok := out[e.path]; !ok {
				out[e.path] = 0
			}
		}
	}
	for _, e := range ents {
		if _, listening := out[e.path]; listening && e.st == "03" {
			out[e.path]++
		}
	}
	return out
}

// procInfo names a process for a report: "apache2 (pid 77): /usr/sbin/apache2 -k start".
func procInfo(env *Env, pid int) string {
	comm, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	cmd, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	s := fmt.Sprintf("%s (pid %d)", strings.TrimSpace(string(comm)), pid)
	if c := strings.TrimSpace(strings.ReplaceAll(string(cmd), "\x00", " ")); c != "" {
		s += ": " + truncate(c, 120)
	}
	return s
}

// socketOwners maps socket inodes to the pids holding them, by reading
// /proc/<pid>/fd links (the same thing ss -p and lsof do). Without root,
// other users' fds are unreadable; hidden reports whether any were.
func socketOwners(env *Env, want map[uint64]bool) (owners map[uint64][]int, hidden bool) {
	owners = map[uint64][]int{}
	if len(want) == 0 {
		return owners, false
	}
	for _, pid := range listPIDs(env) {
		dir := fmt.Sprintf("/proc/%d/fd", pid)
		ents, err := env.Files.ReadDir(dir)
		if err != nil {
			hidden = true
			continue
		}
		for _, e := range ents {
			t, err := env.Files.Readlink(dir + "/" + e.Name())
			if err != nil {
				continue
			}
			s, ok := strings.CutPrefix(t, "socket:[")
			if !ok {
				continue
			}
			ino := atou(strings.TrimSuffix(s, "]"))
			if want[ino] {
				owners[ino] = append(owners[ino], pid)
			}
		}
	}
	return owners, hidden
}

// portHolder finds who listens on a TCP port: "apache2 (pid 77): ..." and evidence.
func portHolder(env *Env, port int) (holder string, ev *Evidence) {
	var lines []string
	want := map[uint64]bool{}
	for _, s := range inetSockets(env, "tcp", "tcp6") {
		if s.state == tcpListen && s.localPort == port {
			want[s.inode] = true
			lines = append(lines, fmt.Sprintf("LISTEN %s (%s, inode %d)", s.local(), s.proto, s.inode))
		}
	}
	if len(want) == 0 {
		return "", nil
	}
	owners, hidden := socketOwners(env, want)
	seen := map[int]bool{}
	var pids []int
	for ino := range want {
		for _, pid := range owners[ino] {
			if !seen[pid] {
				seen[pid] = true
				pids = append(pids, pid)
			}
		}
	}
	sort.Ints(pids) // the parent (master) usually has the lowest pid
	var names []string
	for i, pid := range pids {
		if i < 3 {
			lines = append(lines, "held by "+procInfo(env, pid))
		}
		names = append(names, pid2name(env, pid))
	}
	if len(pids) > 3 {
		lines = append(lines, fmt.Sprintf("... and %d more processes", len(pids)-3))
	}
	switch {
	case len(names) > 0:
		holder = strings.Join(firstN(names, 3), ", ")
	case hidden:
		holder = "a process onduty cannot see (run as root to name it)"
		lines = append(lines, "the owning process's /proc/<pid>/fd is not readable as this user")
	default:
		holder = "an unknown process"
	}
	return holder, &Evidence{Source: "/proc/net/tcp, /proc/net/tcp6, /proc/*/fd  [same as ss -ltnp]", Excerpt: strings.Join(lines, "\n")}
}

func pid2name(env *Env, pid int) string {
	comm, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	return fmt.Sprintf("%s (pid %d)", strings.TrimSpace(string(comm)), pid)
}
