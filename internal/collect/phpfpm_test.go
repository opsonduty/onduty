package collect

import (
	"context"
	"testing"
	"time"
)

func TestPHPFPMPool(t *testing.T) {
	now := time.Now()
	ts := func(d time.Duration) string { return now.Add(-d).Format("02-Jan-2006 15:04:05") }
	env := testEnv(t, map[string]string{
		"/etc/php/8.2/fpm/pool.d/www.conf":  "[www]\nuser = www-data\npm = dynamic\npm.max_children = 2 ; low\nlisten = /run/php/php8.2-fpm.sock\n",
		"/etc/php/8.2/fpm/pool.d/shop.conf": "[shop]\npm = static\npm.max_children = 1\n",
		"/proc/10/comm":                     "php-fpm8.2\n",
		"/proc/10/cmdline":                  "php-fpm: master process (/etc/php/8.2/fpm/php-fpm.conf)\x00",
		"/proc/11/comm":                     "php-fpm8.2\n",
		"/proc/11/cmdline":                  "php-fpm: pool www\x00",
		"/proc/12/comm":                     "php-fpm8.2\n",
		"/proc/12/cmdline":                  "php-fpm: pool www\x00",
		"/proc/13/comm":                     "php-fpm8.2\n",
		"/proc/13/cmdline":                  "php-fpm: pool shop\x00",
		"/var/log/php8.2-fpm.log": "[" + ts(72*time.Hour) + "] WARNING: [pool shop] server reached pm.max_children setting (1), consider raising it\n" +
			"[" + ts(time.Minute) + "] WARNING: [pool www] server reached pm.max_children setting (2), consider raising it\n",
	}, nil)
	f := collectPHPFPM(context.Background(), env)
	if len(f.Records) != 2 {
		t.Fatalf("records: %+v", f.Records)
	}
	shop, www := f.Records[0].Fields, f.Records[1].Fields
	if www["pool"] != "www" || www["workers"] != 2 || www["saturated"] != true || www["max_children_hits"] != 1 {
		t.Errorf("www: %v", www)
	}
	// static pool at max is normal; its warning is 3 days old
	if shop["saturated"] != false || shop["max_children_hits"] != 0 {
		t.Errorf("shop: %v", shop)
	}
}
