package collect

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCronExpandAndTargets(t *testing.T) {
	exp := cronExpand(`pg_dump shop | gzip > /var/backups/pg/shop-$(date +\%F).sql.gz 2>/dev/null`, nil)
	r, a := cronTargets(exp)
	if !reflect.DeepEqual(r, []string{"/var/backups/pg/shop-*.sql.gz"}) || len(a) != 0 {
		t.Errorf("redirects %v archives %v (from %q)", r, a, exp)
	}
	r, a = cronTargets(cronExpand(`tar czf "$DEST/www-`+"`date +%F`"+`.tgz" -C /var/www . >> /var/log/www.log 2>&1`, map[string]string{"DEST": "/srv/backup"}))
	if !reflect.DeepEqual(r, []string{"/var/log/www.log"}) || !reflect.DeepEqual(a, []string{"/srv/backup/www-*.tgz"}) {
		t.Errorf("redirects %v archives %v", r, a)
	}
	_, a = cronTargets(cronExpand(`mysqldump --result-file=/backup/db.sql app`, nil))
	if !reflect.DeepEqual(a, []string{"/backup/db.sql"}) {
		t.Errorf("--result-file: %v", a)
	}
	// Only a command that writes the file counts: a cleanup job removing
	// old backups, or a checksum of one, is not a backup.
	for cmd, want := range map[string][]string{
		`rm -f /var/backups/db-*.sql.gz`:                                     nil,
		`find /var/backups -name db-*.sql.gz -mtime +7 -delete`:              nil,
		`sha256sum /backup/site.tgz > /backup/site.tgz.sha256`:               nil,
		`cp /var/lib/app/state.db /backup/state.bak`:                         {"/backup/state.bak"},
		`rsync -a /backup/site.tgz /mnt/offsite/`:                            nil,
		`sudo -u postgres pg_dump -Fc -f /backup/shop.dump shop`:             {"/backup/shop.dump"},
		`nice -n 19 ionice -c 3 tar czf /backup/www.tgz /var/www`:            {"/backup/www.tgz"},
		`flock -n /var/lock/b.lock timeout 3600 tar czf /backup/x.tar.gz /x`: {"/backup/x.tar.gz"},
		`dd if=/dev/vda of=/backup/disk.img bs=4M`:                           {"/backup/disk.img"},
	} {
		if _, a := cronTargets(cronExpand(cmd, nil)); !reflect.DeepEqual(a, want) {
			t.Errorf("%s: archives %v, want %v", cmd, a, want)
		}
	}
	if got := cronTags(`/x.sh 2>&1 | logger -p local0.info -t sync-invoices`); !reflect.DeepEqual(got, []string{"sync-invoices"}) {
		t.Errorf("tags: %v", got)
	}
	if got := cronTags(`/x.sh | systemd-cat --identifier=nightly`); !reflect.DeepEqual(got, []string{"nightly"}) {
		t.Errorf("systemd-cat tags: %v", got)
	}
}

// TestCronDatedOutputIsNotALog: a dated redirect target used to be read as
// the output file "/backup/db-$(date" and could be reported as never
// written. It is a glob of the files the job writes.
func TestCronDatedOutputIsNotALog(t *testing.T) {
	js := parseCrontab([]byte("30 2 * * * root mysqldump app | gzip > /backup/db-$(date +\\%F).sql.gz\n"), "/etc/cron.d/db", "", true)
	if len(js) != 1 || js[0].output != "" || !reflect.DeepEqual(js[0].artifacts, []string{"/backup/db-*.sql.gz"}) {
		t.Errorf("job: %+v", js)
	}
}

func TestScriptTargets(t *testing.T) {
	a, tags := scriptTargets([]byte(`#!/bin/sh
# nightly
DEST=/srv/backup/www
LOCK=/var/run/site-backup.lock
[ -e "$LOCK" ] && exit 0
tar czf "$DEST/www-$(date +%F).tar.gz" -C /var/www . 2>/dev/null
mysqldump app > "$DEST/app.sql" || echo "failed" >> /var/log/site-backup-errors.log
echo done | logger -t site-backup
`))
	// The error log, written only on failure, is not an output to watch.
	if !reflect.DeepEqual(a, []string{"/srv/backup/www/www-*.tar.gz", "/srv/backup/www/app.sql"}) || !reflect.DeepEqual(tags, []string{"site-backup"}) {
		t.Errorf("artifacts %v tags %v", a, tags)
	}
}

func setMtime(t *testing.T, env *Env, p string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(filepath.Join(env.Files.Root, p), at, at); err != nil {
		t.Fatal(err)
	}
}

func TestCheckArtifact(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	big := strings.Repeat("x", 200<<10)
	files := map[string]string{
		"/b/tiny/db-1.sql.gz": big, "/b/tiny/db-2.sql.gz": big, "/b/tiny/db-3.sql.gz": "\x1f\x8b",
		"/b/shrunk/db-1.sql.gz": big, "/b/shrunk/db-2.sql.gz": big, "/b/shrunk/db-3.sql.gz": big, "/b/shrunk/db-4.sql.gz": strings.Repeat("x", 5<<10),
		"/b/stale/www-1.tgz": big, "/b/stale/www-2.tgz": big,
		"/b/now/dump-1.rdb": big, "/b/now/dump-2.rdb": "",
		"/b/ok/db-1.sql.gz": big, "/b/ok/db-2.sql.gz": big,
	}
	env := testEnv(t, files, nil)
	ages := map[string]time.Duration{
		"/b/tiny/db-1.sql.gz": 3 * day, "/b/tiny/db-2.sql.gz": 2 * day, "/b/tiny/db-3.sql.gz": day,
		"/b/shrunk/db-1.sql.gz": 4 * day, "/b/shrunk/db-2.sql.gz": 3 * day, "/b/shrunk/db-3.sql.gz": 2 * day, "/b/shrunk/db-4.sql.gz": day,
		"/b/stale/www-1.tgz": 6 * day, "/b/stale/www-2.tgz": 5 * day,
		"/b/now/dump-1.rdb": 15 * time.Minute, "/b/now/dump-2.rdb": time.Minute,
		"/b/ok/db-1.sql.gz": 2 * day, "/b/ok/db-2.sql.gz": day,
	}
	for p, a := range ages {
		setMtime(t, env, p, now.Add(-a))
	}
	daily := cronJob{interval: day}
	for pattern, want := range map[string]string{
		"/b/tiny/db-*.sql.gz": "small", "/b/shrunk/db-*.sql.gz": "shrank", "/b/stale/www-*.tgz": "stale",
		"/b/now/dump-*.rdb": "", "/b/ok/db-*.sql.gz": "", "/b/none/x-*.gz": "", "/b/*/x.gz": "",
	} {
		c, bad := checkArtifact(env, pattern, daily, now, true)
		got := ""
		switch {
		case c.small:
			got = "small"
		case c.shrank:
			got = "shrank"
		case c.stale:
			got = "stale"
		}
		if got != want || bad != (want != "") {
			t.Errorf("%s: got %q (bad %v), want %q: %+v", pattern, got, bad, want, c)
		}
	}
	// Without cron running, an old output is not stale: nothing runs it.
	if _, bad := checkArtifact(env, "/b/stale/www-*.tgz", daily, now, false); bad {
		t.Error("stale without cron running")
	}
}

func TestLastRunAndTagLines(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	syslog := strings.Join([]string{
		"2026-12-08T09:00:01.000000+00:00 web1 cache-warm[4410]: ERROR: warmup failed",
		"2026-12-11T10:00:01.000000+00:00 web1 sync-invoices[7001]: starting invoice sync",
		"2026-12-11T10:00:02.000000+00:00 web1 sync-invoices[7001]: sync-invoices.sh: 3: sftp: not found",
		"2026-12-11T10:00:02.000000+00:00 web1 CRON[7000]: (root) CMD (/usr/local/bin/sync-invoices.sh 2>&1 | logger -t sync-invoices)",
		"2026-12-11T11:00:01.000000+00:00 web1 sync-invoices[7101]: starting invoice sync",
		"2026-12-11T11:00:02.000000+00:00 web1 sync-invoices[7101]: ERROR: upload failed",
		"2026-12-11T11:20:01.000000+00:00 web1 cache-warm[7200]: cache warmed: 120 urls",
	}, "\n") + "\n"
	env := testEnv(t, map[string]string{"/var/log/syslog": syslog}, nil)
	env.Now = func() time.Time { return now }
	lines, src := tagLines(context.Background(), env, "sync-invoices")
	if src != "/var/log/syslog" || len(lines) != 4 {
		t.Fatalf("lines from %s: %q", src, lines)
	}
	run, at, timed := lastRun(lines, now)
	if !timed || len(run) != 2 || !strings.Contains(run[1], "ERROR: upload failed") || at.Hour() != 11 {
		t.Errorf("last run %v at %v: %q", timed, at, run)
	}
	// cache-warm's last run is clean; its old error is not in it.
	lines, _ = tagLines(context.Background(), env, "cache-warm")
	if run, _, _ := lastRun(lines, now); len(run) != 1 || strings.Contains(run[0], "ERROR") {
		t.Errorf("cache-warm last run: %q", run)
	}
	if !recentEnough(at, now, time.Hour) || recentEnough(now.Add(-4*time.Hour), now, time.Hour) || !recentEnough(now.Add(-6*24*time.Hour), now, 0) {
		t.Error("recentEnough")
	}
}

const testMbox = `From root@web1  Wed Dec  9 04:10:00 2026
Return-Path: <root@web1>
From: root@web1 (Cron Daemon)
To: root@web1
Subject: Cron <root@web1> /usr/local/bin/cert-sync.sh
X-Cron-Env: <SHELL=/bin/sh>
Date: Wed, 09 Dec 2026 04:10:00 +0000

rsync error: some files/attrs were not transferred (code 23)

From root@web1  Thu Dec 10 04:10:00 2026
From: "(Cron Daemon)" <root@web1>
Subject: Cron <root@web1> /usr/local/bin/cert-sync.sh
Date: Thu, 10 Dec 2026 04:10:00 +0000 (UTC)

rsync: change_dir "/etc/letsencrypt/live" failed: No such file or directory (2)
rsync error: some files/attrs were not transferred (code 23)

From root@web1  Thu Dec 10 07:00:00 2026
From: root@web1 (Cron Daemon)
Subject: Cron <root@web1> /usr/local/bin/disk-report.sh
Date: Thu, 10 Dec 2026 07:00:00 +0000
Status: RO

Filesystem Size Used
/dev/sda1 30G 12G

From maria@example.org  Thu Dec 10 09:00:00 2026
From: Maria <maria@example.org>
Subject: invoice page
Date: Thu, 10 Dec 2026 09:00:00 +0000

customers see an error on the invoice page

From root@web1  Fri Dec 11 04:10:00 2026
From: root@web1 (Cron Daemon)
Subject: Cron <root@web1> /usr/local/bin/cert-sync.sh
Date: Fri, 11 Dec 2026 04:10:00 +0000

rsync: change_dir "/etc/letsencrypt/live" failed: No such file or directory (2)
`

func TestParseCronMail(t *testing.T) {
	ms := parseCronMail([]byte(testMbox))
	if len(ms) != 2 {
		t.Fatalf("want cert-sync and disk-report only (not the personal mail): %+v", ms)
	}
	c, d := ms[0], ms[1]
	if c.cmd != "/usr/local/bin/cert-sync.sh" || c.total != 3 || c.unread != 3 || c.newest.Day() != 11 ||
		len(c.errs) != 1 || !strings.Contains(c.errs[0], "change_dir") {
		t.Errorf("cert-sync: %+v", c)
	}
	if d.cmd != "/usr/local/bin/disk-report.sh" || d.total != 1 || d.unread != 0 || len(d.errs) != 0 {
		t.Errorf("disk-report: %+v", d)
	}
}

// TestCronCollectorNewCases runs the collector over a box with each new
// case: a tiny dated backup from the crontab line, a script whose dated
// archive stopped, a job logging errors under a syslog tag, and unread
// cron mail piling up. Plus a healthy job of each kind.
func TestCronCollectorNewCases(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	big := strings.Repeat("x", 50<<10)
	files := map[string]string{
		"/proc/5/comm": "cron\n",
		"/etc/cron.d/jobs": "MAILTO=root\n" +
			"30 2 * * * root pg_dump shop | gzip > /var/backups/pg/shop-$(date +\\%F).sql.gz\n" +
			"15 1 * * * root /bin/sh /usr/local/bin/site-backup.sh\n" +
			"0 * * * * root /usr/local/bin/sync.sh 2>&1 | logger -t sync-invoices\n" +
			"20 * * * * root /usr/local/bin/warm.sh 2>&1 | logger -t cache-warm\n" +
			"10 4 * * * root /usr/local/bin/cert-sync.sh\n" +
			"45 2 * * * root /usr/local/bin/ok-dump.sh\n",
		"/usr/local/bin/site-backup.sh": "#!/bin/sh\nDEST=/srv/backup/www\ntar czf \"$DEST/www-$(date +%F).tar.gz\" /var/www\n",
		"/usr/local/bin/ok-dump.sh":     "#!/bin/sh\nmysqldump app | gzip > /var/backups/sql/app-$(date +%F).sql.gz\n",
		"/usr/local/bin/sync.sh":        "#!/bin/sh\n", "/usr/local/bin/warm.sh": "#!/bin/sh\n", "/usr/local/bin/cert-sync.sh": "#!/bin/sh\n",
		"/var/backups/pg/shop-a.sql.gz": big, "/var/backups/pg/shop-b.sql.gz": big, "/var/backups/pg/shop-c.sql.gz": "\x1f\x8b\x08",
		"/srv/backup/www/www-a.tar.gz": big, "/srv/backup/www/www-b.tar.gz": big,
		"/var/backups/sql/app-a.sql.gz": big, "/var/backups/sql/app-b.sql.gz": big,
		"/var/log/syslog": "2026-12-11T11:00:01.000000+00:00 web1 sync-invoices[1]: ERROR: upload failed\n" +
			"2026-12-11T11:20:01.000000+00:00 web1 cache-warm[2]: cache warmed\n",
		"/var/mail/root": testMbox,
	}
	env := testEnv(t, files, nil)
	env.Now = func() time.Time { return now }
	for p, a := range map[string]time.Duration{
		"/var/backups/pg/shop-a.sql.gz": 3 * day, "/var/backups/pg/shop-b.sql.gz": 2 * day, "/var/backups/pg/shop-c.sql.gz": day,
		"/srv/backup/www/www-a.tar.gz": 6 * day, "/srv/backup/www/www-b.tar.gz": 5 * day,
		"/var/backups/sql/app-a.sql.gz": 2 * day, "/var/backups/sql/app-b.sql.gz": day,
		"/etc/cron.d/jobs": 60 * day,
	} {
		setMtime(t, env, p, now.Add(-a))
	}
	for _, p := range []string{"/usr/local/bin/site-backup.sh", "/usr/local/bin/ok-dump.sh", "/usr/local/bin/sync.sh", "/usr/local/bin/warm.sh", "/usr/local/bin/cert-sync.sh"} {
		if err := os.Chmod(filepath.Join(env.Files.Root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := collectCron(context.Background(), env)
	by := map[string]map[string]any{}
	for _, r := range f.Records {
		k := r.Fields["kind"].(string) + ":" + r.Fields["job"].(string)
		by[k] = r.Fields
	}
	if len(f.Records) != 4 {
		t.Fatalf("want 4 records, got %d: %v", len(f.Records), by)
	}
	if r := by["job:30 2 * * * pg_dump shop | gzip > /var/backups/pg/shop-$(date +\\%F).sql.gz"]; r == nil || r["artifact_small"] != true ||
		r["artifact_newest"] != "/var/backups/pg/shop-c.sql.gz" || r["artifact_size"] != "3B" || r["artifact_stale"] != false {
		t.Errorf("tiny backup: %v", r)
	}
	if r := by["job:15 1 * * * /bin/sh /usr/local/bin/site-backup.sh"]; r == nil || r["artifact_stale"] != true || r["artifact"] != "/srv/backup/www/www-*.tar.gz" {
		t.Errorf("stale archive (pattern from the script): %v", r)
	}
	if r := by["job:0 * * * * /usr/local/bin/sync.sh 2>&1 | logger -t sync-invoices"]; r == nil || r["log_tag"] != "sync-invoices" || r["syslog_errors"] != 1 {
		t.Errorf("syslog errors: %v", r)
	}
	if r := by["mailbox:/usr/local/bin/cert-sync.sh"]; r == nil || r["mail_unread"] != 3 || r["mailbox"] != "/var/mail/root" {
		t.Errorf("mailbox: %v", r)
	}
	for _, r := range f.Records {
		for _, e := range r.Evidence {
			if strings.Contains(e.Excerpt, "maria") || strings.Contains(e.Excerpt, "invoice page") || strings.Contains(e.Excerpt, "DEST=") {
				t.Errorf("evidence quotes a personal mail or a script: %q", e.Excerpt)
			}
		}
	}
}

// TestReadScript: only "#!" scripts under the script prefixes, never a
// denied path.
func TestReadScript(t *testing.T) {
	r := fixtureRoot(t, map[string]string{
		"/usr/local/bin/a.sh": "#!/bin/sh\necho hi\n", "/usr/local/bin/bin": "\x7fELF...",
		"/tmp/x.sh": "#!/bin/sh\n", "/root/.ssh/id_rsa": "#!/bin/sh\n",
	})
	if _, err := r.ReadScript("/usr/local/bin/a.sh"); err != nil {
		t.Errorf("script: %v", err)
	}
	for _, p := range []string{"/usr/local/bin/bin", "/tmp/x.sh", "/root/.ssh/id_rsa"} {
		if _, err := r.ReadScript(p); err == nil {
			t.Errorf("%s should not be readable as a script", p)
		}
	}
}
