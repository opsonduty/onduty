package collect

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	postfixStatusRe = regexp.MustCompile(`\bstatus=(sent|deferred|bounced)\b(?: \((.*)\))?`)
	postqueueSumRe  = regexp.MustCompile(`in ([0-9]+) Requests?\.`)
	// exim main log: "<id> == addr ... defer (...)" deferred, "=>"/"->" delivered, "**" bounced.
	eximLineRe  = regexp.MustCompile(`\s[0-9A-Za-z]{6}-[0-9A-Za-z]{6,11}-[0-9A-Za-z]{2,4}\s(==|=>|->|\*\*)\s(.*)$`)
	eximDeferRe = regexp.MustCompile(`(?:defer|retry)\b.*$`)
)

// mailFailingMinDeferred deferrals with no delivery at all in the log
// window mean outbound mail is not getting through.
const mailFailingMinDeferred = 5

type mta struct {
	name     string
	binaries []string
	spool    []string // queue directories (message files counted, never opened)
	spoolSuf string   // only count files with this suffix ("" = all)
	logs     []string
	count    []string // allow-listed fallback command printing the queue size
}

var mtas = []mta{
	{
		name: "postfix", binaries: []string{"/usr/sbin/postfix"},
		spool: []string{"/var/spool/postfix/incoming", "/var/spool/postfix/active", "/var/spool/postfix/deferred", "/var/spool/postfix/hold", "/var/spool/postfix/maildrop"},
		logs:  []string{"/var/log/mail.log", "/var/log/maillog", "/var/log/mail/mail.log", "/var/log/postfix.log"},
		count: []string{"postqueue", "-p"},
	},
	{
		name: "exim", binaries: []string{"/usr/sbin/exim4", "/usr/sbin/exim"},
		spool: []string{"/var/spool/exim4/input", "/var/spool/exim/input"}, spoolSuf: "-H",
		logs:  []string{"/var/log/exim4/mainlog", "/var/log/exim/main.log", "/var/log/exim/mainlog"},
		count: []string{"exim", "-bpc"},
	},
}

func collectMailQueue(ctx context.Context, env *Env) *Fact {
	f := newFact("mail_queue")
	for _, m := range mtas {
		bin := ""
		for _, b := range m.binaries {
			if env.Files.Exists(b) {
				bin = b
				break
			}
		}
		if bin == "" {
			continue
		}
		fields := map[string]any{"mta": m.name, "binary": bin}
		var ev []Evidence

		// Queue size from the spool (metadata only).
		// File times say nothing about message age: postfix sets a deferred
		// file's mtime to its next retry time. So only counts are reported.
		queued, deferred, denied := 0, 0, false
		var parts []string
		for _, dir := range m.spool {
			n := 0
			err := env.Files.WalkMeta(dir, 500000, nil, func(p string, _ fs.FileInfo) {
				if m.spoolSuf != "" && !strings.HasSuffix(p, m.spoolSuf) {
					return
				}
				n++
			})
			if errors.Is(err, fs.ErrPermission) {
				denied = true
				continue
			}
			if err != nil && !errors.Is(err, ErrWalkBudget) {
				continue // not this distro's spool path
			}
			queued += n
			if strings.HasSuffix(dir, "/deferred") {
				deferred = n
			}
			parts = append(parts, fmt.Sprintf("%s: %d", dir, n))
		}
		source := "file count in " + strings.Join(m.spool, ", ") + "  [message contents are never read]"
		if denied {
			// Spool not readable as this user: ask the MTA (read-only).
			bin := m.count[0]
			if m.name == "exim" && strings.HasSuffix(fields["binary"].(string), "exim4") {
				bin = "exim4"
			}
			if res, err := env.Runner.Run(ctx, bin, m.count[1:]...); err == nil && res.ExitCode == 0 {
				q, ok := queueCount(res.Stdout)
				if ok {
					queued, parts, source = q, []string{lastLines(res.Stdout, 1)[0]}, res.Cmd
				} else {
					// No summary line: unknown, not empty.
					env.vis().limit("mail: " + res.Cmd + " gave no queue summary; the " + m.name + " queue size is unknown")
					fields["queue_unknown"] = true
				}
			} else {
				env.vis().limit("mail: the " + m.name + " queue could not be read as this user; its size is unknown")
				fields["queue_unknown"] = true
			}
		}
		fields["queued"] = queued
		fields["deferred"] = deferred
		ev = append(ev, Evidence{Source: source, Excerpt: strings.Join(parts, "\n")})

		// Delivery results from the mail log.
		sent, def, bounced, reasons, last, logEv := mailLogStats(env, m)
		fields["log_sent"], fields["log_deferred"], fields["log_bounced"] = sent, def, bounced
		top, topN := topReason(reasons)
		fields["top_reason"], fields["top_reason_count"] = top, topN
		fields["delivery_failing"] = def >= mailFailingMinDeferred && sent == 0
		fields["port25_blocked"] = regexp.MustCompile(`:25: (Connection timed out|Network is unreachable)`).MatchString(top)
		fields["last_deferred"] = last
		ev = append(ev, logEv...)
		f.add(fields, ev...)
	}
	return f
}

func queueCount(out string) (int, bool) {
	out = strings.TrimSpace(out)
	if strings.Contains(out, "Mail queue is empty") {
		return 0, true
	}
	if m := postqueueSumRe.FindStringSubmatch(out); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	if n, err := strconv.Atoi(out); err == nil { // exim -bpc
		return n, true
	}
	return 0, false
}

func mailLogStats(env *Env, m mta) (sent, deferred, bounced int, reasons map[string]int, lastDeferred string, ev []Evidence) {
	reasons = map[string]int{}
	for _, lp := range m.logs {
		b, err := env.Files.Tail(lp, 1<<20)
		if err != nil {
			continue
		}
		var defLines []string
		fileSent := 0
		for _, l := range strings.Split(string(b), "\n") {
			kind, reason := "", ""
			if m.name == "postfix" {
				if mm := postfixStatusRe.FindStringSubmatch(l); mm != nil {
					kind, reason = mm[1], mm[2]
				}
			} else if mm := eximLineRe.FindStringSubmatch(l); mm != nil {
				switch mm[1] {
				case "==":
					kind, reason = "deferred", eximDeferRe.FindString(mm[2])
				case "=>", "->":
					kind = "sent"
				case "**":
					kind = "bounced"
				}
			}
			switch kind {
			case "sent":
				sent++
				fileSent++
			case "bounced":
				bounced++
			case "deferred":
				deferred++
				// postfix prefixes repeats of a known-bad next hop with this; same cause.
				reason = strings.TrimPrefix(strings.TrimSpace(reason), "delivery temporarily suspended: ")
				reasons[truncate(reason, 200)]++
				lastDeferred = strings.TrimSpace(l)
				defLines = append(defLines, strings.TrimSpace(l))
			}
		}
		if len(defLines) > 0 {
			ex := fmt.Sprintf("%d deferred, %d delivered in the last 1 MiB of the log; last deferrals:\n", len(defLines), fileSent) +
				strings.Join(defLines[max(0, len(defLines)-3):], "\n")
			ev = append(ev, Evidence{Source: lp, Excerpt: ex})
		}
	}
	return
}

func topReason(reasons map[string]int) (string, int) {
	keys := make([]string, 0, len(reasons))
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if reasons[keys[i]] != reasons[keys[j]] {
			return reasons[keys[i]] > reasons[keys[j]]
		}
		return keys[i] < keys[j]
	})
	if len(keys) == 0 {
		return "", 0
	}
	return keys[0], reasons[keys[0]]
}
