package collect

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMySQLTooManyConnections(t *testing.T) {
	est := func(sl int, remotePort string) string {
		return "   1: 0100007F:0CEA 0100007F:" + remotePort + " 01 00000000:00000000 00:00000000 00000000   999        0 " + itoa(1000+sl) + " 1\n"
	}
	tcp := tcpHeader +
		"   0: 00000000:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000   999        0 900 1\n" +
		est(1, "A000") + est(2, "A001") + est(3, "A002") +
		// the client side of a local connection (remote port 3306) is not a server connection
		"   5: 0100007F:A000 0100007F:0CEA 01 00000000:00000000 00:00000000 00000000     0        0 2000 1\n"
	env := testEnv(t, map[string]string{
		"/usr/sbin/mariadbd":                      "ELF",
		"/proc/40/comm":                           "mariadbd\n",
		"/proc/40/cmdline":                        "/usr/sbin/mariadbd\x00--user=mysql\x00",
		"/proc/net/tcp":                           tcp,
		"/etc/mysql/my.cnf":                       "[client]\nmax_connections = 9999\n[mysqld]\nmax_connections = 500\n",
		"/etc/mysql/mariadb.conf.d/60-tuning.cnf": "[mariadb]\nmax-connections=3 # tiny\n",
		"/var/log/shop/app.log":                   ago(time.Hour, isoLayout) + " shop: ok\n" + ago(time.Hour, isoLayout) + " shop: ERROR 1040 (HY000): Too many connections\n",
		// one listening socket, two accepted clients, one client end (no path), one other server
		"/proc/net/unix": "Num       RefCount Protocol Flags    Type St Inode Path\n" +
			"0000000000000000: 00000002 00000000 00010000 0001 01 100 /run/mysqld/mysqld.sock\n" +
			"0000000000000000: 00000003 00000000 00000000 0001 03 101 /run/mysqld/mysqld.sock\n" +
			"0000000000000000: 00000003 00000000 00000000 0001 03 102 /run/mysqld/mysqld.sock\n" +
			"0000000000000000: 00000003 00000000 00000000 0001 03 103\n" +
			"0000000000000000: 00000003 00000000 00000000 0001 03 104 /run/php/php-fpm.sock\n",
	}, nil)
	f := collectMySQL(context.Background(), env)
	if len(f.Records) != 1 {
		t.Fatalf("records: %+v", f.Records)
	}
	r := f.Records[0].Fields
	if r["max_connections"] != 3 || r["connections"] != 5 || r["conn_pct"] != 167 || r["too_many_hits"] != 1 {
		t.Fatalf("record: %v", r)
	}
	if !strings.Contains(r["max_connections_source"].(string), "60-tuning.cnf") {
		t.Errorf("source: %v", r["max_connections_source"])
	}
}

func TestMySQLAbsent(t *testing.T) {
	env := testEnv(t, map[string]string{"/var/log/ftp.log": "421 Too many connections"}, nil)
	if f := collectMySQL(context.Background(), env); len(f.Records) != 0 {
		t.Fatalf("no MySQL on the box, got %+v", f.Records)
	}
}
