package playbook

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/opsonduty/onduty/internal/collect"
	"github.com/opsonduty/onduty/playbooks"
)

func TestCond(t *testing.T) {
	rec := map[string]any{"use_pct": 97, "big": uint64(1 << 40), "ratio": 2.5, "running": false, "name": "Nginx", "state": "failed"}
	cases := []struct {
		c    string
		want bool
	}{
		{"use_pct >= 95", true}, {"use_pct > 97", false}, {"use_pct == 97", true}, {"use_pct != 97", false},
		{"use_pct < 100", true}, {"use_pct <= 96", false},
		{"big > 1000", true}, {"ratio >= 2", true},
		{"running == false", true}, {"running != false", false}, {"running == true", false},
		{"name == Nginx", true}, {`name == "Nginx"`, true}, {"name contains nGiN", true}, {"state == failed", true},
		{"missing == 1", false}, {"missing != 1", false},
		{"name > 3", false}, // type mismatch never matches
	}
	for _, tc := range cases {
		c, err := parseCond(tc.c)
		if err != nil {
			t.Fatalf("parseCond(%q): %v", tc.c, err)
		}
		if got := c.eval(rec); got != tc.want {
			t.Errorf("%q = %v, want %v", tc.c, got, tc.want)
		}
	}
	for _, bad := range []string{"", "use_pct", "use_pct >> 3", "Use_pct > 3", "x > abc", "x contains 3", `x == "unterminated`} {
		if _, err := parseCond(bad); err == nil {
			t.Errorf("parseCond(%q) should fail", bad)
		}
	}
}

func TestBuiltinPlaybooksLoad(t *testing.T) {
	pbs, err := Load(playbooks.FS)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, pb := range pbs {
		ids[pb.ID] = true
	}
	for _, want := range []string{"disk-full", "oom-kill", "runaway-cpu", "high-load", "service-down", "ssl-expiring", "systemd-failed"} {
		if !ids[want] {
			t.Errorf("missing built-in playbook %s", want)
		}
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"nofact.yaml":  "id: nofact\ntitle: t\nseverity: info\nwhen: [a == 1]\nfinding: x\n",
		"nocond.yaml":  "id: nocond\ntitle: t\nseverity: info\nfact: f\nfinding: x\n",
		"badsev.yaml":  "id: badsev\ntitle: t\nseverity: urgent\nfact: f\nwhen: [a == 1]\nfinding: x\n",
		"badtmpl.yaml": "id: badtmpl\ntitle: t\nseverity: info\nfact: f\nwhen: [a == 1]\nfinding: '{{.a'\n",
		"typo.yaml":    "id: typo\ntitle: t\nseverity: info\nfact: f\nwen: [a == 1]\nwhen: [a == 1]\nfinding: x\n",
		"other.yaml":   "id: mismatch\ntitle: t\nseverity: info\nfact: f\nwhen: [a == 1]\nfinding: x\n",
	}
	for name, body := range cases {
		if _, err := Load(fstest.MapFS{name: {Data: []byte(body)}}); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
}

func builtin(t *testing.T, id string) *Playbook {
	t.Helper()
	pbs, err := Load(playbooks.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, pb := range pbs {
		if pb.ID == id {
			return pb
		}
	}
	t.Fatalf("no playbook %s", id)
	return nil
}

func facts(name string, recs ...map[string]any) collect.Facts {
	f := &collect.Fact{Name: name, Status: collect.StatusOK}
	for i, r := range recs {
		f.Records = append(f.Records, collect.Record{Fields: r, Evidence: []collect.Evidence{{Source: name, Excerpt: string(rune('A' + i))}}})
	}
	return collect.Facts{name: f}
}

func TestPlaybooks(t *testing.T) {
	cases := []struct {
		id       string
		facts    collect.Facts
		fire     bool
		severity Severity
		contains []string
	}{
		{"disk-full", facts("filesystems",
			map[string]any{"mount": "/", "use_pct": 40, "inode_pct": 3},
			map[string]any{"mount": "/var", "fstype": "ext4", "source": "/dev/sdb1", "use_pct": 96, "inode_pct": 10, "avail_h": "1.1G", "size_h": "30G"},
			map[string]any{"mount": "/data", "fstype": "tmpfs", "source": "tmpfs", "use_pct": 100, "inode_pct": 1, "avail_h": "0B", "size_h": "32M"},
		), true, Critical, []string{"/data (tmpfs on tmpfs) is 100% full", "du -xh --max-depth=2 /data"}},
		{"disk-full", facts("filesystems", map[string]any{"mount": "/", "use_pct": 12, "inode_pct": 98}), true, Warning, []string{"inodes 98% used"}},
		{"disk-full", facts("filesystems", map[string]any{"mount": "/", "use_pct": 94, "inode_pct": 3}), false, "", nil},
		{"disk-full", facts("filesystems", map[string]any{"mount": "/srv", "fstype": "ext4", "source": "/dev/sdb1", "use_pct": 30, "avail_h": "2.7G", "size_h": "3.9G", "inode_pct": 99,
			"crowded_dir": "/srv/www/sessions", "crowded_dir_entries": 40}),
			true, Critical, []string{"inodes 99% used. Most files: /srv/www/sessions (40 entries)", "run out of inodes: too many files", "even though 2.7G is free", "du --inodes -x /srv", "ls -lt /srv/www/sessions"}},

		{"oom-kill", facts("oom_kills", map[string]any{"source": "kernel", "process": "java", "pid": "4300", "count": 2, "cgroup": "", "unit": "", "memory_limit": "", "cgroup_limit": false, "in_container": false}),
			true, Critical, []string{"killed java (last pid 4300), 2 time(s)", "the machine had available"}},
		{"oom-kill", facts("oom_kills", map[string]any{"source": "cgroup", "process": "", "count": uint64(1), "cgroup": "/", "unit": "", "memory_limit": "64M", "cgroup_limit": true, "in_container": false}),
			true, Critical, []string{"in cgroup /, memory limit 64M", "its cgroup memory limit (64M)"}},
		{"oom-kill", facts("oom_kills"), false, "", nil},
		// A kill at a container's own memory limit is not the host's problem.
		{"oom-kill", facts("oom_kills", map[string]any{"source": "kernel", "process": "nginx", "pid": "869600", "count": 3, "cgroup_limit": true, "in_container": true, "container": "67eec02770f7"}), false, "", nil},
		{"oom-kill-container", facts("oom_kills", map[string]any{"source": "kernel", "process": "nginx", "processes": "nginx x3, tail x1", "pid": "869600", "count": 4, "cgroup": "/system.slice/docker-67ee.scope",
			"memory_limit": "", "cgroup_limit": true, "in_container": true, "container": "67eec02770f7", "container_name": "shop-web", "container_engine": "docker", "container_removed": false}),
			true, Warning, []string{"fired 4 time(s) this boot inside docker container shop-web (67eec02770f7), at the container's own memory limit: nginx x3, tail x1. The host itself did not run out of memory", "docker stats --no-stream shop-web"}},
		{"oom-kill-container", facts("oom_kills", map[string]any{"source": "cgroup", "process": "", "processes": "", "count": uint64(4), "cgroup": "/system.slice/docker-67ee.scope",
			"memory_limit": "64M", "cgroup_limit": true, "in_container": true, "container": "67eec02770f7", "container_name": "", "container_engine": "docker", "container_removed": false}),
			true, Warning, []string{"fired 4 time(s) this boot inside docker container 67eec02770f7, at the container's own memory limit (64M). The host"}},
		{"oom-kill-container", facts("oom_kills", map[string]any{"process": "java", "count": 1, "in_container": false, "container_removed": false}), false, "", nil},
		// A container docker ps -a no longer lists: history, not a current problem.
		{"oom-kill-container", facts("oom_kills", map[string]any{"process": "nginx", "count": 2, "in_container": true, "container": "67eec02770f7", "container_removed": true}), false, "", nil},
		{"oom-kill-container-removed", facts("oom_kills", map[string]any{"source": "kernel", "process": "nginx", "processes": "nginx x1, tail x1", "count": 2, "cgroup": "/system.slice/docker-67ee.scope",
			"cgroup_limit": true, "in_container": true, "container": "67eec02770f7", "container_name": "", "container_engine": "docker", "container_removed": true}),
			true, Info, []string{"inside docker container 67eec02770f7, since removed, at the container's own memory limit: nginx x1, tail x1", "not a current problem"}},
		{"oom-kill-container-removed", facts("oom_kills", map[string]any{"process": "nginx", "count": 2, "in_container": true, "container": "67eec02770f7", "container_removed": false}), false, "", nil},

		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "this container (memory limit 64M)", "cgroup": "/", "memory_limit": "64M", "pressure_file": "/sys/fs/cgroup/memory.pressure", "psi": true, "headroom_pct": 0,
			"stall_pct": 0.6, "refaults_per_s": 6280, "majfaults_per_s": 6281, "top_process": "search-indexer", "top_pid": 29, "top_majfaults_per_s": 6276}),
			true, Warning, []string{"search-indexer (pid 29) is thrashing in this container (memory limit 64M): 6280 refaults/s and 6281 major faults/s, tasks stalled on memory 0.6% of the time; search-indexer alone takes 6276 major faults/s",
				"past the memory limit (64M)", "cat /sys/fs/cgroup/memory.pressure"}},
		// PSI high, few refaults (stalls in reclaim): still pressure, critical at 50%.
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "the whole machine", "cgroup": "", "memory_limit": "", "pressure_file": "/proc/pressure/memory", "psi": true, "headroom_pct": 4,
			"stall_pct": 55.0, "refaults_per_s": 40, "majfaults_per_s": 900, "top_process": "", "top_pid": 0}),
			true, Critical, []string{"Thrashing in the whole machine", "stalled on memory 55% of the time", "past the RAM", "cat /proc/pressure/memory"}},
		// Page-cache churn on a host with memory to spare (seen on the bench
		// host during docker builds): refaults, but nothing is short.
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "the whole machine", "psi": true, "stall_pct": 0.0, "refaults_per_s": 1828, "majfaults_per_s": 4, "headroom_pct": 72}), false, "", nil},
		// At the limit, but cheap churn: a healthy busy 64 MiB container
		// while onduty starts (healthy-memory-busy on almalinux:8, 3 of 20 runs).
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "this container (memory limit 64M)", "psi": true, "stall_pct": 2.2, "refaults_per_s": 6194, "majfaults_per_s": 37, "headroom_pct": 0}), false, "", nil},
		// Same churn without PSI (RHEL 8 boots without it).
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "this container (memory limit 64M)", "psi": false, "stall_pct": 0.0, "refaults_per_s": 6194, "majfaults_per_s": 37, "headroom_pct": 0}), false, "", nil},
		// Refaults at 50000/s with a modest stall (memory-thrashing on almalinux:8).
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "this container (memory limit 64M)", "psi": true, "stall_pct": 1.0, "refaults_per_s": 51446, "majfaults_per_s": 18, "headroom_pct": 6}), true, Warning, nil},
		// Stalled 8% at the limit, few refaults.
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "this container (memory limit 64M)", "psi": true, "stall_pct": 8.0, "refaults_per_s": 900, "majfaults_per_s": 18, "headroom_pct": 2}), true, Warning, nil},
		// Busy but fitting: some refaults, little stall.
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "the whole machine", "psi": true, "stall_pct": 3.0, "refaults_per_s": 300, "majfaults_per_s": 300}), false, "", nil},
		{"memory-thrashing", facts("memory_pressure", map[string]any{"scope": "the whole machine", "psi": false, "stall_pct": 0.0, "refaults_per_s": 0, "majfaults_per_s": 0}), false, "", nil},

		{"cron-silent-failure", facts("cron", map[string]any{"kind": "job", "job": "30 2 * * * pg_dump shop | gzip > /var/backups/pg/shop-$(date +\\%F).sql.gz", "user": "root", "source": "/etc/cron.d/pg-backup",
			"artifact": "/var/backups/pg/shop-*.sql.gz", "artifact_newest": "/var/backups/pg/shop-2026-12-10.sql.gz", "artifact_size": "20B", "artifact_prev_size": "2.0M",
			"artifact_small": true, "artifact_shrank": true, "artifact_stale": false}),
			true, Critical, []string{"its newest output /var/backups/pg/shop-2026-12-10.sql.gz is only 20B (the ones before: 2.0M)", "what it writes is empty", "ls -lt /var/backups/pg/shop-*.sql.gz"}},
		{"cron-silent-failure", facts("cron", map[string]any{"kind": "job", "job": "15 1 * * * /usr/local/bin/site-backup.sh", "user": "root", "source": "/etc/cron.d/site-backup",
			"artifact": "/srv/backup/www/www-*.tar.gz", "artifact_age": "5d19h", "artifact_small": false, "artifact_shrank": false, "artifact_stale": true}),
			true, Critical, []string{"its newest output (/srv/backup/www/www-*.tar.gz) was written 5d19h ago", "stopped producing its output"}},
		{"cron-silent-failure", facts("cron", map[string]any{"kind": "job", "job": "0 * * * * /usr/local/bin/sync.sh 2>&1 | logger -t sync-invoices", "user": "root", "source": "/etc/cron.d/billing",
			"log_tag": "sync-invoices", "syslog_errors": 2, "syslog_last_error": "sync-invoices[7001]: ERROR: upload failed"}),
			true, Warning, []string{"it logs errors to syslog as sync-invoices, last: sync-invoices[7001]: ERROR: upload failed", "only to syslog under the tag sync-invoices", "journalctl -t sync-invoices"}},
		{"cron-silent-failure", facts("cron", map[string]any{"kind": "mailbox", "job": "/usr/local/bin/cert-sync.sh", "user": "root", "source": "/var/mail/root", "mailbox": "/var/mail/root",
			"mail_total": 12, "mail_unread": 12, "mailbox_size": "12K", "mail_age": "1d16h", "last_error": "rsync error: some files/attrs were not transferred (code 23)"}),
			true, Warning, []string{`12 unread mails from cron pile up in /var/mail/root (12K) for job "/usr/local/bin/cert-sync.sh", the newest 1d16h ago says: rsync error`, "nobody reads that mailbox", "mail -f /var/mail/root"}},
		{"cron-silent-failure", facts("cron", map[string]any{"kind": "job", "job": "0 2 * * * /x.sh > /var/out/sums", "user": "root", "source": "/etc/cron.d/x",
			"output": "/var/out/sums", "stale": true, "output_age": "never written"}),
			true, Critical, []string{"its output /var/out/sums was never written"}},
		{"cron-silent-failure", facts("cron", map[string]any{"kind": "job", "job": "x", "artifact_small": false, "artifact_shrank": false, "artifact_stale": false}), false, "", nil},

		{"runaway-cpu", facts("processes", map[string]any{"pid": 77, "comm": "report-worker", "user": "root", "cpu_pct": 99.6, "age_h": "5m", "cmdline": "/bin/sh /usr/local/bin/report-worker", "housekeeping": false}),
			true, Warning, []string{"report-worker (pid 77, user root) is using 99.6% CPU", "top -p 77"}},
		{"runaway-cpu", facts("processes", map[string]any{"pid": 35, "comm": "dnf", "user": "root", "cpu_pct": 98.4, "age_h": "8s", "cmdline": "/usr/libexec/platform-python /usr/bin/dnf makecache --timer", "housekeeping": true}), false, "", nil},
		{"runaway-cpu", facts("processes", map[string]any{"pid": 1, "comm": "x", "cpu_pct": 30.0}), false, "", nil},

		{"disk-filling", facts("filesystems", map[string]any{"mount": "/var", "use_pct": 70.0, "growing": true, "fill_eta_s": 500, "grow_rate_h": "17M/s", "avail_h": "8.2G", "fill_eta_h": "8m", "top_file": "/var/log/app/debug.log", "top_file_size_h": "64M", "top_file_writer": "java (pid 9)", "writer_housekeeping": false}),
			true, Critical, []string{"/var is 70% full and growing 17M/s", "open in java (pid 9)"}},
		{"disk-filling", facts("filesystems", map[string]any{"mount": "/", "use_pct": 71.0, "growing": true, "fill_eta_s": 499, "top_file": "/var/cache/dnf/x/primary.xml.gz", "top_file_writer": "dnf (pid 37)", "writer_housekeeping": true}), false, "", nil},

		{"high-load", facts("load", map[string]any{"load1": 9.5, "load5": 8.0, "load15": 4.0, "ncpu": 2, "load1_per_cpu": 4.8}), true, Critical, []string{"9.5 (1m)", "see runaway-cpu findings"}},
		{"high-load", facts("load", map[string]any{"load1": 4.4, "load5": 1.4, "load15": 0.6, "ncpu": 2, "load1_per_cpu": 2.2, "top_cpu": "yes x6, ~199% CPU total; java (pid 77), ~12% CPU"}),
			true, Warning, []string{"2.2 per CPU. Busiest: yes x6, ~199% CPU total; java (pid 77), ~12% CPU", "(here: yes x6, ~199% CPU total"}},
		{"high-load", facts("load", map[string]any{"load1": 1.0, "ncpu": 2, "load1_per_cpu": 0.5}), false, "", nil},

		{"service-down", facts("services", map[string]any{"name": "nginx", "binary": "/usr/sbin/nginx", "running": false, "expected_running": true, "unit": "",
			"last_error": `[emerg] 8#8: unknown directive "locaton" in /etc/nginx/conf.d/shop.conf:4`}),
			true, Critical, []string{`unknown directive "locaton"`, "sudo nginx -t"}},
		{"service-down", facts("services", map[string]any{"name": "mysql", "binary": "/usr/sbin/mysqld", "running": false, "expected_running": true, "unit": "mysql.service", "last_error": ""}),
			true, Critical, []string{"logged no error", "journalctl -u mysql.service"}},
		{"service-down", facts("services", map[string]any{"name": "nginx", "binary": "/usr/sbin/nginx", "running": false, "expected_running": true, "unit": "",
			"last_error": "", "unreadable_logs": "/var/log/nginx/error.log"}),
			true, Critical, []string{"could not be read with the current permissions", "run onduty as root"}},
		{"service-down", facts("services", map[string]any{"name": "nginx", "running": false, "expected_running": false}), false, "", nil},
		{"service-down", facts("services", map[string]any{"name": "nginx", "running": true, "expected_running": true}), false, "", nil},

		{"ssl-expiring", facts("certs", map[string]any{"names": "shop.example.test", "days_left": 2, "expired": false, "not_after_date": "2026-12-12",
			"path": "/etc/ssl/shop/fullchain.pem", "self_signed": true, "referenced_by": "/etc/nginx/conf.d/shop.conf"}),
			true, Critical, []string{"shop.example.test expires in 2 days (2026-12-12)", "self-signed"}},
		{"ssl-expiring", facts("certs", map[string]any{"names": "a.test", "days_left": -3, "expired": true, "not_after_date": "2026-12-06", "path": "/x"}),
			true, Critical, []string{"EXPIRED on 2026-12-06"}},
		{"ssl-expiring", facts("certs", map[string]any{"names": "a.test", "days_left": 10, "expired": false, "path": "/x"}), true, Warning, nil},
		{"ssl-expiring", facts("certs", map[string]any{"names": "a.test", "days_left": 80}), false, "", nil},

		{"systemd-failed", facts("systemd_failed", map[string]any{"unit": "backup.service", "description": "Nightly backup", "active": "failed", "last_log": "exit-code"}),
			true, Warning, []string{"backup.service (Nightly backup) is in failed state"}},
	}
	for i, tc := range cases {
		f := builtin(t, tc.id).Evaluate(tc.facts)
		if (f != nil) != tc.fire {
			t.Errorf("case %d %s: fired=%v, want %v", i, tc.id, f != nil, tc.fire)
			continue
		}
		if f == nil {
			continue
		}
		if f.Severity != tc.severity {
			t.Errorf("case %d %s: severity %s, want %s", i, tc.id, f.Severity, tc.severity)
		}
		all := f.Summary + "\n" + f.RootCause + "\n" + strings.Join(f.NextSteps, "\n")
		if strings.Contains(all, "<no value>") || strings.Contains(all, "template error") {
			t.Errorf("case %d %s: rendering problem: %s", i, tc.id, all)
		}
		for _, want := range tc.contains {
			if !strings.Contains(all, want) {
				t.Errorf("case %d %s: %q not in\n%s", i, tc.id, want, all)
			}
		}
		if len(f.Evidence) == 0 {
			t.Errorf("case %d %s: a finding without evidence", i, tc.id)
		}
	}
}

func TestWorstRecordFirstAndEvidenceOnlyFromMatches(t *testing.T) {
	f := builtin(t, "disk-full").Evaluate(facts("filesystems",
		map[string]any{"mount": "/ok", "use_pct": 10, "inode_pct": 1},
		map[string]any{"mount": "/var", "use_pct": 96, "inode_pct": 1},
		map[string]any{"mount": "/data", "use_pct": 100, "inode_pct": 1},
	))
	if !strings.HasPrefix(f.Summary, "/data") || len(f.Details) != 2 {
		t.Fatalf("summary %q details %v", f.Summary, f.Details)
	}
	for _, e := range f.Evidence {
		if e.Excerpt == "A" {
			t.Fatal("evidence from a non-matching record leaked into the finding")
		}
	}
}

func TestUnavailableFactNeverFires(t *testing.T) {
	fs := facts("services", map[string]any{"name": "nginx", "running": false, "expected_running": true})
	fs["services"].Status = collect.StatusUnavailable
	if f := builtin(t, "service-down").Evaluate(fs); f != nil {
		t.Fatal("playbook fired on an unavailable fact")
	}
}

func TestEvaluateAllOrdersBySeverity(t *testing.T) {
	pbs, _ := Load(playbooks.FS)
	all := collect.Facts{}
	for k, v := range facts("systemd_failed", map[string]any{"unit": "x.service", "active": "failed"}) {
		all[k] = v
	}
	for k, v := range facts("oom_kills", map[string]any{"process": "java", "count": 1, "in_container": false}) {
		all[k] = v
	}
	got := EvaluateAll(pbs, all)
	if len(got) != 2 || got[0].ID != "oom-kill" || got[1].ID != "systemd-failed" {
		t.Fatalf("order: %v", got)
	}
}

// TestAllMatchedRecordsAreDetailed: more matches than maxRecords used to be
// dropped silently. Every match gets a detail line (the text reports cap
// them visibly); evidence is still bounded.
func TestAllMatchedRecordsAreDetailed(t *testing.T) {
	var recs []map[string]any
	for i := 1; i <= 8; i++ {
		recs = append(recs, map[string]any{"source": "kernel", "process": fmt.Sprintf("p%d", i), "pid": "1", "count": 10 - i, "cgroup_limit": false, "in_container": false})
	}
	recs[7]["count"] = 0 // does not match
	f := builtin(t, "oom-kill").Evaluate(facts("oom_kills", recs...))
	if f == nil || len(f.Details) != 7 || len(f.Evidence) != maxRecords {
		t.Fatalf("details %d, evidence %d", len(f.Details), len(f.Evidence))
	}
	if !strings.Contains(f.Details[6], "killed p7") {
		t.Errorf("last detail: %s", f.Details[6])
	}
}

// TestContainerOOMDetailsAndSteps: several containers make one finding
// with one detail line per container, and a removed container's finding
// suggests nothing to inspect (docker stats/inspect would fail on it).
func TestContainerOOMDetailsAndSteps(t *testing.T) {
	rec := func(id, name, procs string, n int, removed bool) map[string]any {
		return map[string]any{"source": "kernel", "process": "nginx", "processes": procs, "count": n, "cgroup": "/system.slice/docker-" + id + ".scope",
			"cgroup_limit": true, "in_container": true, "container": id, "container_name": name, "container_engine": "docker", "container_removed": removed}
	}
	f := builtin(t, "oom-kill-container").Evaluate(facts("oom_kills",
		rec("8512f5f1013a", "batch-job", "nginx x1, tail x1", 2, false), rec("67eec02770f7", "shop-web", "nginx x3", 3, false)))
	if f == nil || len(f.Details) != 2 || f.Details[0] != "container shop-web: nginx x3" || f.Details[1] != "container batch-job: nginx x1, tail x1" {
		t.Fatalf("details: %q", f.Details)
	}
	g := builtin(t, "oom-kill-container-removed").Evaluate(facts("oom_kills", rec("67eec02770f7", "", "nginx x3", 3, true)))
	if g == nil || g.Severity != Info {
		t.Fatalf("removed: %+v", g)
	}
	if steps := strings.Join(g.NextSteps, "\n"); strings.Contains(steps, "docker stats") || strings.Contains(steps, "docker inspect") || strings.Contains(steps, "docker logs") {
		t.Errorf("a removed container cannot be inspected: %s", steps)
	}
}

// TestMissExplainsTheGate: a playbook that does not fire says what it
// read and which gate stopped it, from its own conditions.
func TestMissExplainsTheGate(t *testing.T) {
	pb := builtin(t, "memory-thrashing")
	churn := facts("memory_pressure", map[string]any{"scope": "this container (memory limit 64M)", "psi": true,
		"stall_pct": 2.2, "refaults_per_s": 6194, "majfaults_per_s": 37, "headroom_pct": 0})
	m := pb.Miss(churn)
	if len(m) != 1 {
		t.Fatalf("miss = %v", m)
	}
	want := "none of: stall_pct >= 5 (is 2.2), refaults_per_s >= 10000 (is 6194), majfaults_per_s >= 1000 (is 37)"
	if m[0]["blocked_by"] != want || m[0]["refaults_per_s"] != 6194 || m[0]["headroom_pct"] != 0 || m[0]["scope"] == nil {
		t.Errorf("miss = %v", m[0])
	}
	roomy := facts("memory_pressure", map[string]any{"stall_pct": 12.0, "refaults_per_s": 53175, "majfaults_per_s": 6, "headroom_pct": 14})
	if got := pb.Miss(roomy)[0]["blocked_by"]; got != "when: headroom_pct <= 10 (is 14)" {
		t.Errorf("blocked_by = %v", got)
	}
	firing := facts("memory_pressure", map[string]any{"stall_pct": 12.0, "refaults_per_s": 53175, "majfaults_per_s": 6, "headroom_pct": 0})
	if m := pb.Miss(firing); m != nil {
		t.Errorf("a firing playbook has no miss: %v", m)
	}
}
