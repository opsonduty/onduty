package collect

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// mysqlDefaultMaxConn is max_connections when nothing sets it (MySQL and MariaDB).
const mysqlDefaultMaxConn = 151

var (
	mysqlCnfFiles = []string{"/etc/my.cnf", "/etc/mysql/my.cnf", "/etc/mysql/mariadb.cnf"}
	mysqlCnfDirs  = []string{"/etc/my.cnf.d", "/etc/mysql/conf.d", "/etc/mysql/mariadb.conf.d", "/etc/mysql/mysql.conf.d"}
	// Option groups the server reads.
	mysqlServerGroupRe = regexp.MustCompile(`^(mysqld|mariadb|mariadbd|server)(-[0-9.]+)?$`)
	mysqlCmdOptRe      = regexp.MustCompile(`--(max[-_]connections|port)=([0-9]+)`)
	tooManyConnRe      = regexp.MustCompile(`(?i)too many connections`)
)

type mysqlCnf struct {
	maxConn int
	maxSrc  string
	port    int
	files   []string
}

// readMySQLConfig applies option files in the order the server reads them;
// the last value wins.
func readMySQLConfig(env *Env) mysqlCnf {
	c := mysqlCnf{maxConn: mysqlDefaultMaxConn, maxSrc: "default (151)", port: 3306}
	paths := append([]string{}, mysqlCnfFiles...)
	for _, d := range mysqlCnfDirs {
		paths = append(paths, logsIn(env, d, regexp.MustCompile(`\.cnf$`))...)
	}
	for _, p := range paths {
		b, err := env.Files.ReadFile(p)
		if err != nil {
			continue
		}
		c.files = append(c.files, p)
		group := ""
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || l[0] == '#' || l[0] == ';' || l[0] == '!' {
				continue
			}
			if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
				group = strings.ToLower(strings.TrimSpace(l[1 : len(l)-1]))
				continue
			}
			if !mysqlServerGroupRe.MatchString(group) {
				continue
			}
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				continue
			}
			k = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(k)), "-", "_")
			v = strings.Trim(strings.TrimSpace(strings.SplitN(v, "#", 2)[0]), `"'`)
			n, err := strconv.Atoi(v)
			if err != nil {
				continue
			}
			switch k {
			case "max_connections":
				c.maxConn, c.maxSrc = n, fmt.Sprintf("%s [%s] max_connections = %d", p, group, n)
			case "port":
				c.port = n
			}
		}
	}
	return c
}

// isMySQLSocket matches the server socket under its usual names
// (/run/mysqld/mysqld.sock, /var/lib/mysql/mysql.sock, ...).
func isMySQLSocket(p string) bool {
	base := p[strings.LastIndexByte(p, '/')+1:]
	return base == "mysqld.sock" || base == "mysql.sock" || base == "mariadb.sock"
}

func collectMySQL(_ context.Context, env *Env) *Fact {
	f := newFact("mysql")
	comms := processComms(env)
	pids := append(append([]int{}, comms["mysqld"]...), comms["mariadbd"]...)
	sort.Ints(pids)
	installed := false
	for _, s := range services {
		if s.name == "mysql" {
			for _, b := range s.binaries {
				installed = installed || env.Files.Exists(b)
			}
		}
	}
	cnf := readMySQLConfig(env)
	if !installed && len(pids) == 0 && len(cnf.files) == 0 {
		return f // no MySQL on this box
	}

	fields := map[string]any{
		"running": len(pids) > 0, "max_connections": cnf.maxConn, "max_connections_source": cnf.maxSrc,
		"port": cnf.port,
	}
	var ev []Evidence
	if len(pids) > 0 {
		// The running server's command line beats the option files.
		cmd, _ := env.Files.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pids[0]))
		for _, m := range mysqlCmdOptRe.FindAllStringSubmatch(strings.ReplaceAll(string(cmd), "\x00", " "), -1) {
			n, _ := strconv.Atoi(m[2])
			if strings.HasPrefix(m[1], "max") {
				fields["max_connections"], fields["max_connections_source"] = n, "command line --"+m[1]+"="+m[2]
			} else {
				fields["port"] = n
			}
		}
		port := fields["port"].(int)
		maxConn := fields["max_connections"].(int)

		// Client connections: established TCP to the server port plus
		// accepted connections on the server's unix socket. Both come from
		// world-readable /proc/net tables (like SHOW STATUS Threads_connected).
		tcp := 0
		for _, s := range inetSockets(env, "tcp", "tcp6") {
			if s.state == tcpEstablished && s.localPort == port {
				tcp++
			}
		}
		unixConns := 0
		var sockPaths []string
		for p, n := range unixServerConns(env, isMySQLSocket) {
			unixConns += n
			sockPaths = append(sockPaths, p)
		}
		sort.Strings(sockPaths)
		conns := tcp + unixConns
		fields["connections"] = conns
		if maxConn > 0 {
			fields["conn_pct"] = ceilPct(uint64(conns), uint64(maxConn))
		}
		ex := fmt.Sprintf("%d client connections: %d TCP to port %d, %d over the unix socket", conns, tcp, port, unixConns)
		if len(sockPaths) > 0 {
			ex += " (" + strings.Join(sockPaths, ", ") + ")"
		}
		ex += fmt.Sprintf("\nmax_connections = %d (%s)", maxConn, fields["max_connections_source"])
		ev = append(ev, Evidence{Source: "/proc/net/tcp, /proc/net/tcp6, /proc/net/unix  [like SHOW STATUS LIKE 'Threads_connected']", Excerpt: ex})
	}

	// Clients log the refusal (ERROR 1040), the server usually does not.
	logs := appLogs(env)
	for _, s := range services {
		if s.name == "mysql" {
			logs = dedupe(append(logs, s.logs...))
		}
	}
	scan := scanRecentLogs(env, logs, tooManyConnRe, 256<<10)
	fields["too_many_hits"] = scan.count
	fields["last_hit"] = scan.last
	ev = append(ev, scan.evidence...)
	f.add(fields, ev...)
	return f
}
