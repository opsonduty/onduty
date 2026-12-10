package collect

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

var (
	nginxRootRe   = regexp.MustCompile(`^\s*root\s+["']?([^"';\s]+)["']?\s*;`)
	nginxUserRe   = regexp.MustCompile(`^\s*user\s+([A-Za-z0-9._-]+)`)
	apacheRootRe  = regexp.MustCompile(`(?i)^\s*DocumentRoot\s+["']?([^"'\s]+)["']?`)
	apacheUserRe  = regexp.MustCompile(`(?i)^\s*User\s+(\S+)`)
	apacheEnvUser = regexp.MustCompile(`(?m)^\s*export\s+APACHE_RUN_USER=["']?([A-Za-z0-9._-]+)`)
	// The web server could not read or traverse a file or directory.
	webPermRe = regexp.MustCompile(`(?i)\(13: Permission denied\)|permission denied: .*(AH00529|AH00035|AH00132)|AH00035|AH00132|AH00529|because search permissions are missing|file permissions deny server access`)
	// An index file: denied, the site's front page cannot be served.
	indexFileRe = regexp.MustCompile(`^index\.[a-z0-9]+$`)
	webPathRe   = regexp.MustCompile(`"(/[^"]+)"|filesystem path '(/[^']+)'|: (/[^ ,]+)`)
	// A 403 in a combined/common access log line: `"GET / HTTP/1.1" 403 153`.
	access403Re = regexp.MustCompile(`" 403 `)
	accessReqRe = regexp.MustCompile(`" [1-5][0-9]{2} `)
)

type webServer struct {
	name, defUserDeb, defUserRH string
	procs                       []string
	confs                       []string
	confDirs                    []string
	rootRe, userRe              *regexp.Regexp
	errLogs, accessLogs         []string
}

var webServers = []webServer{
	{
		name: "nginx", defUserDeb: "www-data", defUserRH: "nginx", procs: []string{"nginx"},
		confs: []string{"/etc/nginx/nginx.conf"}, confDirs: []string{"/etc/nginx/conf.d", "/etc/nginx/sites-enabled"},
		rootRe: nginxRootRe, userRe: nginxUserRe,
		errLogs: []string{"/var/log/nginx/error.log"}, accessLogs: []string{"/var/log/nginx/access.log"},
	},
	{
		name: "apache", defUserDeb: "www-data", defUserRH: "apache", procs: []string{"apache2", "httpd"},
		confs: []string{"/etc/apache2/apache2.conf", "/etc/httpd/conf/httpd.conf"}, confDirs: []string{"/etc/apache2/sites-enabled", "/etc/httpd/conf.d"},
		rootRe: apacheRootRe, userRe: apacheUserRe,
		errLogs: []string{"/var/log/apache2/error.log", "/var/log/httpd/error_log"}, accessLogs: []string{"/var/log/apache2/access.log", "/var/log/httpd/access_log"},
	},
}

type webIdent struct {
	name     string
	uid, gid uint32
	groups   map[uint32]bool
}

// lookupUser resolves a user name (or numeric uid) and its groups from /etc/passwd and /etc/group.
func lookupUser(env *Env, name string) (webIdent, bool) {
	id := webIdent{name: name, groups: map[uint32]bool{}}
	pb, _ := env.Files.ReadFile("/etc/passwd")
	found := false
	for _, l := range strings.Split(string(pb), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 4 || (f[0] != name && f[2] != name) {
			continue
		}
		u, err1 := strconv.ParseUint(f[2], 10, 32)
		g, err2 := strconv.ParseUint(f[3], 10, 32)
		if err1 != nil || err2 != nil {
			continue
		}
		id.name, id.uid, id.gid, found = f[0], uint32(u), uint32(g), true
		id.groups[id.gid] = true
		break
	}
	if !found {
		return id, false
	}
	gb, _ := env.Files.ReadFile("/etc/group")
	for _, l := range strings.Split(string(gb), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 4 {
			continue
		}
		for _, m := range strings.Split(f[3], ",") {
			if strings.TrimSpace(m) == id.name {
				if g, err := strconv.ParseUint(f[2], 10, 32); err == nil {
					id.groups[uint32(g)] = true
				}
			}
		}
	}
	return id, true
}

// may reports whether id has all the permission bits in want (4 r, 2 w, 1 x) on info.
func (id webIdent) may(info fs.FileInfo, want fs.FileMode) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || id.uid == 0 {
		return true
	}
	m := info.Mode().Perm()
	switch {
	case st.Uid == id.uid:
		return (m>>6)&want == want
	case id.groups[st.Gid]:
		return (m>>3)&want == want
	}
	return m&want == want
}

func ownerOf(env *Env, info fs.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "?"
	}
	names := userNames(env)
	u := strconv.Itoa(int(st.Uid))
	if n, ok := names[u]; ok {
		u = n
	}
	g := strconv.Itoa(int(st.Gid))
	gb, _ := env.Files.ReadFile("/etc/group")
	for _, l := range strings.Split(string(gb), "\n") {
		if f := strings.Split(l, ":"); len(f) > 2 && f[2] == g {
			g = f[0]
			break
		}
	}
	return u + ":" + g
}

// webUser finds the user the server's workers run as: a non-root worker
// process first, then the config, then the distro default.
func webUser(env *Env, s webServer, comms map[string][]int) string {
	names := userNames(env)
	for _, p := range s.procs {
		for _, pid := range comms[p] {
			if u := procUser(env, pid, names); u != "root" && u != "0" && u != "?" {
				return u
			}
		}
	}
	for _, c := range s.confs {
		b, err := env.Files.ReadFile(c)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if m := s.userRe.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				u := m[1]
				if strings.Contains(u, "APACHE_RUN_USER") {
					if eb, err := env.Files.ReadFile("/etc/apache2/envvars"); err == nil {
						if em := apacheEnvUser.FindStringSubmatch(string(eb)); em != nil {
							return em[1]
						}
					}
					continue
				}
				return strings.TrimSuffix(u, ";")
			}
		}
	}
	if env.Files.Exists("/etc/debian_version") {
		return s.defUserDeb
	}
	return s.defUserRH
}

// docRoots lists the absolute document roots configured for s.
func docRoots(env *Env, s webServer) map[string]string {
	out := map[string]string{} // root -> config file
	files := append([]string{}, s.confs...)
	for _, d := range s.confDirs {
		ents, err := env.Files.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !strings.HasPrefix(e.Name(), ".") {
				files = append(files, d+"/"+e.Name())
			}
		}
	}
	for _, c := range files {
		b, err := env.Files.ReadFile(c)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "#") {
				continue
			}
			if m := s.rootRe.FindStringSubmatch(l); m != nil && strings.HasPrefix(m[1], "/") && !strings.Contains(m[1], "$") {
				r := filepath.Clean(m[1])
				if _, ok := out[r]; !ok {
					out[r] = c
				}
			}
		}
	}
	return out
}

// pathAccess walks every component of root and reports the first one id
// cannot traverse (x) or, for root itself, read (r+x).
func pathAccess(env *Env, id webIdent, root string) (ok bool, blocker string, lines []string) {
	parts := strings.Split(strings.TrimPrefix(root, "/"), "/")
	cur := "/"
	for i := -1; i < len(parts); i++ {
		if i >= 0 {
			cur = filepath.Join(cur, parts[i])
		}
		info, err := env.Files.StatMeta(cur)
		if err != nil {
			return true, "", lines // missing: not a permission problem
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		want := fs.FileMode(1)
		if cur == root {
			want = 5
		}
		allowed := id.may(info, want)
		lines = append(lines, fmt.Sprintf("%s %-10s %s", info.Mode(), ownerOf(env, info), cur))
		if !allowed {
			need := "search (x)"
			if want == 5 {
				need = "read and search (r-x)"
			}
			return false, fmt.Sprintf("%s (%s %s) gives %s no %s permission", cur, info.Mode(), ownerOf(env, info), id.name, need), lines
		}
	}
	// The usual index files must be readable too.
	for _, n := range []string{"index.html", "index.php", "index.htm"} {
		p := filepath.Join(root, n)
		info, err := env.Files.StatMeta(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %-10s %s", info.Mode(), ownerOf(env, info), p))
		if !id.may(info, 4) {
			return false, fmt.Sprintf("%s (%s %s) is not readable by %s", p, info.Mode(), ownerOf(env, info), id.name), lines
		}
	}
	return true, "", lines
}

func collectWebroot(_ context.Context, env *Env) *Fact {
	f := newFact("webroot")
	comms := processComms(env)
	for _, s := range webServers {
		installed := false
		for _, c := range s.confs {
			installed = installed || env.Files.Exists(c)
		}
		if !installed {
			continue
		}
		user := webUser(env, s, comms)
		id, known := lookupUser(env, user)

		perm := scanRequestLogs(env, s.errLogs, webPermRe, 256<<10)
		denied := map[string]int{}
		for _, e := range perm.evidence {
			for _, l := range strings.Split(e.Excerpt, "\n") {
				if !webPermRe.MatchString(l) {
					continue
				}
				if m := webPathRe.FindStringSubmatch(l); m != nil {
					denied[m[1]+m[2]+m[3]]++
				}
			}
		}
		n403, nReq := 0, 0
		var last403 string
		for _, al := range s.accessLogs {
			b, err := env.Files.Tail(al, 512<<10)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(b), "\n") {
				if accessReqRe.MatchString(l) {
					nReq++
				}
				if access403Re.MatchString(l) {
					n403++
					last403 = al + ": " + strings.TrimSpace(l)
				}
			}
		}

		roots := docRoots(env, s)
		// Denied paths outside every configured root (an alias, a root set
		// by a variable): their directory stands in as the root.
		for p := range denied {
			inRoot := false
			for r := range roots {
				if p == r || strings.HasPrefix(p, r+"/") || strings.HasPrefix(r, p+"/") {
					inRoot = true
				}
			}
			if !inRoot {
				roots[filepath.Dir(p)] = "(from the error log)"
			}
		}
		names := make([]string, 0, len(roots))
		for r := range roots {
			names = append(names, r)
		}
		sort.Strings(names)
		for _, root := range names {
			fields := map[string]any{
				"server": s.name, "docroot": root, "config": roots[root], "web_user": user,
				"perm_errors": 0, "http_403": n403, "requests": nReq,
			}
			var ev []Evidence
			hits, isolated := sitePermErrors(denied, root)
			fields["perm_errors_isolated"] = isolated
			if hits > 0 {
				fields["perm_errors"], fields["last_perm_error"] = hits, perm.last
				ev = append(ev, perm.evidence...)
			}
			if known {
				ok, blocker, lines := pathAccess(env, id, root)
				fields["readable"] = ok
				if !ok {
					fields["blocker"] = blocker
					ev = append(ev, Evidence{Source: "stat of each path component  [like namei -l " + root + "]", Excerpt: strings.Join(lines, "\n") + "\n=> " + blocker})
				}
			}
			if n403 > 0 && (hits > 0 || fields["readable"] == false) {
				fields["last_403"] = last403
				ev = append(ev, Evidence{Source: strings.Join(s.accessLogs, " or "), Excerpt: fmt.Sprintf("%d of the last %d requests answered 403; last: %s", n403, nReq, truncate(last403, 300))})
			}
			f.add(fields, ev...)
		}
	}
	return f
}

// sitePermErrors counts the permission errors that say the site cannot be
// served: the docroot or a directory above it, an index file, or at least
// minDeniedFiles different files. A denied dot-file (.env, .git/config,
// .htpasswd) is protected on purpose and probed by every scanner; a single
// other denied file is a file problem, not the site's. Those are returned as
// isolated, for context only.
func sitePermErrors(denied map[string]int, root string) (hits, isolated int) {
	files, fileHits, dotHits := 0, 0, 0
	for p, n := range denied {
		switch {
		case p == root || strings.HasPrefix(root, p+"/"):
			hits += n
		case !strings.HasPrefix(p, root+"/"):
		case strings.Contains(p[len(root):], "/."):
			dotHits += n
		case indexFileRe.MatchString(filepath.Base(p)):
			hits += n
		default:
			files++
			fileHits += n
		}
	}
	if files >= minDeniedFiles {
		return hits + fileHits, dotHits
	}
	return hits, fileHits + dotHits
}

const minDeniedFiles = 3
