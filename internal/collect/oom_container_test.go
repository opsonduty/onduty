package collect

import (
	"context"
	"strings"
	"testing"
)

const (
	ctrA = "67eec02770f75ca1eef02a31c5cf31faf724870d9d2605ae67927a6c22fff26c"
	ctrB = "8512f5f1013a8a1d2c3b4e5f60718293a4b5c6d7e8f9012345678901234567ab"
)

// oomLog is in the format the kernel logs on a Docker host (Linux 4.19+):
// the oom-kill: line names the cgroup whose limit was hit, the next line
// the process.
var oomLog = strings.Join([]string{
	// 1. nginx killed at container A's 64M limit, three times.
	"2026-12-10T21:00:01+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=docker-" + ctrA + ".scope,mems_allowed=0,oom_memcg=/system.slice/docker-" + ctrA + ".scope,task_memcg=/system.slice/docker-" + ctrA + ".scope,task=nginx,pid=869600,uid=0",
	"2026-12-10T21:00:01+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 869600 (nginx) total-vm:10660kB, anon-rss:1308kB, file-rss:1044kB, shmem-rss:4kB, UID:0 pgtables:56kB oom_score_adj:1000",
	"2026-12-10T21:00:02+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=docker-" + ctrA + ".scope,mems_allowed=0,oom_memcg=/system.slice/docker-" + ctrA + ".scope,task_memcg=/system.slice/docker-" + ctrA + ".scope,task=nginx,pid=869601,uid=0",
	"2026-12-10T21:00:02+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 869601 (nginx) total-vm:10660kB, anon-rss:1308kB, file-rss:1044kB, shmem-rss:4kB, UID:0 pgtables:56kB oom_score_adj:1000",
	// 2. a host service killed at its own MemoryMax=.
	"2026-12-10T21:01:00+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=/,mems_allowed=0,oom_memcg=/system.slice/nginx.service,task_memcg=/system.slice/nginx.service,task=nginx,pid=900,uid=33",
	"2026-12-10T21:01:00+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 900 (nginx) total-vm:10660kB, anon-rss:1308kB, file-rss:1044kB, shmem-rss:4kB, UID:33 pgtables:56kB oom_score_adj:0",
	// 3. the whole machine ran out: a process in container B was the victim,
	// but this is the host's problem.
	"2026-12-10T21:02:00+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_NONE,nodemask=(null),cpuset=docker-" + ctrB + ".scope,mems_allowed=0,global_oom,task_memcg=/system.slice/docker-" + ctrB + ".scope,task=java,pid=1200,uid=0",
	"2026-12-10T21:02:00+00:00 vm01 kernel: Out of memory: Killed process 1200 (java) total-vm:4194304kB, anon-rss:3145728kB, file-rss:0kB, shmem-rss:0kB, UID:0 pgtables:6000kB oom_score_adj:0",
	// 4. seen on a real host: one oom-kill: line, then two kills in the same
	// container; the second (tail) has no oom-kill: line of its own.
	"2026-12-10T19:22:35+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=docker-" + ctrB + ".scope,mems_allowed=0,oom_memcg=/system.slice/docker-" + ctrB + ".scope,task_memcg=/system.slice/docker-" + ctrB + ".scope,task=nginx,pid=785942,uid=33",
	"2026-12-10T19:22:35+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 785942 (nginx) total-vm:11044kB, anon-rss:1624kB, file-rss:1548kB, shmem-rss:0kB, UID:33 pgtables:52kB oom_score_adj:1000",
	"2026-12-10T19:22:35+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 785925 (tail) total-vm:67060kB, anon-rss:64700kB, file-rss:1272kB, shmem-rss:0kB, UID:0 pgtables:176kB oom_score_adj:0",
	// 5. container A again, nginx's pid 869600 reused is irrelevant: one more kill.
	"2026-12-10T21:03:00+00:00 vm01 kernel: oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=docker-" + ctrA + ".scope,mems_allowed=0,oom_memcg=/system.slice/docker-" + ctrA + ".scope,task_memcg=/system.slice/docker-" + ctrA + ".scope,task=nginx,pid=869700,uid=0",
	"2026-12-10T21:03:00+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 869700 (nginx) total-vm:10660kB, anon-rss:1308kB, file-rss:1044kB, shmem-rss:4kB, UID:0 pgtables:56kB oom_score_adj:1000",
}, "\n") + "\n"

const journalK = "journalctl -k -b --no-pager -o short-iso -n 5000"
const dockerPS = "docker ps -a --no-trunc --format {{.ID}} {{.Names}}"

func oomRecords(t *testing.T, files map[string]string, run fakeRunner) map[string]map[string]any {
	t.Helper()
	f := collectOOMKills(context.Background(), testEnv(t, files, run))
	out := map[string]map[string]any{}
	for _, r := range f.Records {
		// Host kills are one record per process, container kills one per container.
		k := r.Fields["process"].(string) + "@"
		if c := r.Fields["container"].(string); c != "" {
			k = "@" + c
		}
		if _, dup := out[k]; dup {
			t.Fatalf("two records for %s", k)
		}
		out[k] = r.Fields
	}
	return out
}

// TestOOMInContainerIsAttributed: on a Docker host, kills at a container's
// memory limit belong to that container (named via docker ps), not to the
// host; a host service's kill and a whole-machine OOM stay the host's.
func TestOOMInContainerIsAttributed(t *testing.T) {
	recs := oomRecords(t, map[string]string{"/proc/self/cgroup": "0::/user.slice/user-1000.slice/session-51.scope\n", "/proc/sys/kernel/hostname": "vm01\n"},
		fakeRunner{
			journalK: {Stdout: oomLog},
			dockerPS: {Stdout: ctrB + " batch-job\n" + ctrA + " shop-web\n"},
		})
	if len(recs) != 4 {
		t.Fatalf("records: %v", recs)
	}
	if b := recs["@8512f5f1013a"]; b == nil || b["container_name"] != "batch-job" || b["count"] != 2 || b["processes"] != "nginx x1, tail x1" || b["container_removed"] != false {
		t.Errorf("container B, both its kills in one record: %v", b)
	}
	c := recs["@67eec02770f7"]
	if c == nil || c["in_container"] != true || c["container_name"] != "shop-web" || c["container_engine"] != "docker" || c["count"] != 3 || c["processes"] != "nginx x3" || c["process"] != "nginx" {
		t.Errorf("container kill: %v", c)
	}
	if h := recs["nginx@"]; h == nil || h["in_container"] != false || h["count"] != 1 || h["cgroup"] != "/system.slice/nginx.service" {
		t.Errorf("host service kill: %v", h)
	}
	if g := recs["java@"]; g == nil || g["in_container"] != false || g["cgroup_limit"] != false {
		t.Errorf("whole-machine OOM must stay the host's: %v", g)
	}
}

// TestOOMContainerWithoutDocker: no docker CLI (or no socket access): the
// kill is still attributed, by short id.
func TestOOMContainerWithoutDocker(t *testing.T) {
	recs := oomRecords(t, nil, fakeRunner{journalK: {Stdout: oomLog}})
	// Without docker ps, nothing says the container is gone.
	if c := recs["@67eec02770f7"]; c == nil || c["in_container"] != true || c["container_name"] != "" || c["container_removed"] != false {
		t.Errorf("container kill: %v", c)
	}
}

// TestOOMInOwnContainerIsTheHost: when onduty runs inside container A, A is
// the host it diagnoses.
func TestOOMInOwnContainerIsTheHost(t *testing.T) {
	recs := oomRecords(t, map[string]string{"/proc/self/cgroup": "0::/\n", "/proc/sys/kernel/hostname": ctrA[:12] + "\n"},
		fakeRunner{journalK: {Stdout: oomLog}})
	if c := recs["nginx@"]; c == nil || c["in_container"] != false || c["count"] != 4 {
		t.Errorf("own container's kills are the host's: %v", c)
	}
}

// TestOOMOldKernelContainer: kernels before 4.19 say "Task in X killed as a
// result of limit of Y" (cgroupfs driver: /docker/<id>).
func TestOOMOldKernelContainer(t *testing.T) {
	log := "[Thu Dec 10 10:05:00 2026] Task in /docker/" + ctrA + " killed as a result of limit of /docker/" + ctrA + "\n" +
		"[Thu Dec 10 10:05:00 2026] Memory cgroup out of memory: Kill process 77 (php-fpm) score 1000 or sacrifice child\n" +
		"[Thu Dec 10 10:05:00 2026] Killed process 77 (php-fpm) total-vm:524288kB, anon-rss:262144kB, file-rss:0kB\n" +
		"[Thu Dec 10 10:06:00 2026] Out of memory: Kill process 4300 (java) score 912 or sacrifice child\n" +
		"[Thu Dec 10 10:06:00 2026] Killed process 4300 (java) total-vm:4194304kB, anon-rss:3145728kB\n"
	ev := parseOOMLines(log)
	if len(ev) != 2 || ev[0].cgroup != "/docker/"+ctrA || ev[1].cgroup != "" {
		t.Fatalf("events: %+v", ev)
	}
	c := newContainers(testEnv(t, nil, nil))
	if id, eng := c.of(ev[0].cgroup); id != ctrA || eng != "docker" {
		t.Errorf("of(%s) = %s %s", ev[0].cgroup, id, eng)
	}
	for _, cg := range []string{"", "/", "/system.slice/nginx.service", "/user.slice/user-1000.slice/session-51.scope"} {
		if id, _ := c.of(cg); id != "" {
			t.Errorf("of(%q) = %s, want the host", cg, id)
		}
	}
	if id, eng := c.of("/kubepods.slice/kubepods-burstable.slice/kubepods-burstable-pod1.slice/cri-containerd-" + ctrB + ".scope"); id != ctrB || eng != "kubernetes" {
		t.Errorf("kubernetes: %s %s", id, eng)
	}
}

// TestOOMCutByWindowIsNotTheHost: the kernel log is read as its last N
// lines. A memcg kill whose oom-kill: line fell just before that window has
// no known cgroup: it must not become a host CRITICAL, but is not hidden.
func TestOOMCutByWindowIsNotTheHost(t *testing.T) {
	log := "2026-12-10T19:22:35+00:00 vm01 kernel: Memory cgroup out of memory: Killed process 785925 (tail) total-vm:67060kB, anon-rss:64700kB, file-rss:1272kB, shmem-rss:0kB, UID:0 pgtables:176kB oom_score_adj:0\n" +
		"2026-12-10T19:30:00+00:00 vm01 kernel: Out of memory: Killed process 1200 (java) total-vm:4194304kB, anon-rss:3145728kB, file-rss:0kB, shmem-rss:0kB, UID:0 pgtables:6000kB oom_score_adj:0\n" +
		oomLog
	env := testEnv(t, nil, fakeRunner{journalK: {Stdout: log}})
	env.Vis = NewVisibility()
	f := collectOOMKills(context.Background(), env)
	for _, r := range f.Records {
		if r.Fields["process"] == "tail" && r.Fields["container"] == "" {
			t.Errorf("a kill with an unknown cgroup was counted as the host's: %v", r.Fields)
		}
		if r.Fields["process"] == "java" && r.Fields["count"] != 2 {
			t.Errorf("global kills are the host's whatever the window: %v", r.Fields)
		}
	}
	_, limits := env.Vis.Snapshot()
	if len(limits) != 1 || !strings.Contains(limits[0], "1 OOM kill(s)") {
		t.Errorf("limits: %v", limits)
	}
	// Old kernels never log oom-kill: lines: nothing is cut there.
	if ev := parseOOMLines("Memory cgroup out of memory: Killed process 9 (x) total-vm:1kB\n"); len(ev) != 1 || ev[0].cut {
		t.Errorf("old kernel: %+v", ev)
	}
}

// TestOOMRemovedContainer: docker ps -a answers but does not list the
// container whose kills the kernel logged: it has since been removed.
func TestOOMRemovedContainer(t *testing.T) {
	recs := oomRecords(t, nil, fakeRunner{journalK: {Stdout: oomLog}, dockerPS: {Stdout: ctrB + " batch-job\n"}})
	if a := recs["@67eec02770f7"]; a == nil || a["container_removed"] != true || a["container_name"] != "" {
		t.Errorf("container A was removed: %v", a)
	}
	if b := recs["@8512f5f1013a"]; b == nil || b["container_removed"] != false {
		t.Errorf("container B still exists: %v", b)
	}
	// docker ps failing (no socket access) is not "removed".
	recs = oomRecords(t, nil, fakeRunner{journalK: {Stdout: oomLog}, dockerPS: {ExitCode: 1, Stderr: "permission denied while trying to connect to the Docker daemon socket"}})
	if a := recs["@67eec02770f7"]; a == nil || a["container_removed"] != false {
		t.Errorf("unknown is not removed: %v", a)
	}
}

// TestOOMContainerEvidence: one evidence entry per container, holding the
// oom-kill: line that names the container's cgroup and each process's
// newest kill.
func TestOOMContainerEvidence(t *testing.T) {
	f := collectOOMKills(context.Background(), testEnv(t, nil, fakeRunner{journalK: {Stdout: oomLog}}))
	for _, r := range f.Records {
		if r.Fields["container"] != "8512f5f1013a" {
			continue
		}
		if len(r.Evidence) != 1 {
			t.Fatalf("evidence: %+v", r.Evidence)
		}
		lines := strings.Split(r.Evidence[0].Excerpt, "\n")
		if len(lines) != 3 || !strings.Contains(lines[0], "oom_memcg=/system.slice/docker-"+ctrB) ||
			!strings.Contains(lines[1], "(nginx)") || !strings.Contains(lines[2], "(tail)") {
			t.Errorf("excerpt:\n%s", r.Evidence[0].Excerpt)
		}
		return
	}
	t.Fatal("no record for container B")
}

// TestOOMContainerNotCountedTwice: a running container's cgroup also
// counts its kills in memory.events; the kernel log already reported them.
func TestOOMContainerNotCountedTwice(t *testing.T) {
	cg := "/sys/fs/cgroup/system.slice/docker-" + ctrA + ".scope"
	files := map[string]string{
		"/sys/fs/cgroup/cgroup.controllers": "memory\n",
		"/sys/fs/cgroup/memory.events":      "oom 0\noom_kill 0\n",
		cg + "/memory.events":               "oom 3\noom_kill 3\n",
		cg + "/memory.max":                  "67108864\n",
		"/proc/sys/kernel/hostname":         "vm01\n",
	}
	f := collectOOMKills(context.Background(), testEnv(t, files, fakeRunner{journalK: {Stdout: oomLog}}))
	n := 0
	for _, r := range f.Records {
		if r.Fields["container"] == ctrA[:12] {
			n++
		}
	}
	if n != 1 {
		t.Errorf("container A has %d records, want 1", n)
	}
}

// TestOOMBriefEvidence: the terminal and markdown reports show only the
// "Killed process" lines (timestamp, pid, name, anon-rss) and the short
// container id; the full kernel lines stay in Excerpt for JSON.
func TestOOMBriefEvidence(t *testing.T) {
	f := collectOOMKills(context.Background(), testEnv(t, map[string]string{"/proc/sys/kernel/hostname": "vm01\n"},
		fakeRunner{journalK: {Stdout: oomLog}}))
	var ctr, host *Evidence
	for i, r := range f.Records {
		switch {
		case r.Fields["container"] == "67eec02770f7":
			ctr = &f.Records[i].Evidence[0]
		case r.Fields["process"] == "java" && r.Fields["in_container"] == false:
			host = &f.Records[i].Evidence[0]
		}
	}
	if ctr == nil || host == nil {
		t.Fatalf("records: %+v", f.Records)
	}
	if !strings.Contains(ctr.Excerpt, "oom-kill:constraint=CONSTRAINT_MEMCG") || !strings.Contains(ctr.Excerpt, ctrA) {
		t.Errorf("excerpt must keep the full kernel lines: %q", ctr.Excerpt)
	}
	want := "container 67eec02770f7\n2026-12-10T21:03:00+00:00 Killed process 869700 (nginx), anon-rss:1308kB"
	if ctr.Brief != want {
		t.Errorf("container brief:\n%s\nwant:\n%s", ctr.Brief, want)
	}
	if strings.Contains(ctr.Brief, ctrA) || strings.Contains(ctr.Brief, "total-vm") {
		t.Errorf("brief has the long parts: %q", ctr.Brief)
	}
	if host.Brief != "2026-12-10T21:02:00+00:00 Killed process 1200 (java), anon-rss:3145728kB" {
		t.Errorf("host brief: %q", host.Brief)
	}
}

func TestBriefOOMLine(t *testing.T) {
	for in, want := range map[string]string{
		"[Thu Dec 10 10:05:00 2026] Killed process 77 (php-fpm) total-vm:524288kB, anon-rss:262144kB, file-rss:0kB": "[Thu Dec 10 10:05:00 2026] Killed process 77 (php-fpm), anon-rss:262144kB",
		"Out of memory: Killed process 5 (x) total-vm:1kB":                                                          "Killed process 5 (x)",
		"no kill here": "no kill here",
	} {
		if got := briefOOMLine(in); got != want {
			t.Errorf("briefOOMLine(%q) = %q, want %q", in, got, want)
		}
	}
}
