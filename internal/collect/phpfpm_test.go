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
		"/etc/php/8.2/fpm/pool.d/www.conf":  "[www]\nuser = www-data\npm = dynamic\npm.max_children = 2 ; low\nlisten = /run/php/php8.2-fpm.sock\nslowlog = /var/log/php-fpm/$pool-slow.log\n",
		"/etc/php/8.2/fpm/pool.d/shop.conf": "[shop]\npm = static\npm.max_children = 1\n",
		"/proc/10/comm":                     "php-fpm8.2\n",
		"/proc/10/cmdline":                  "php-fpm: master process (/etc/php/8.2/fpm/php-fpm.conf)\x00",
		"/proc/11/comm":                     "php-fpm8.2\n",
		"/proc/11/cmdline":                  "php-fpm: pool www\x00",
		"/proc/12/comm":                     "php-fpm8.2\n",
		"/proc/12/cmdline":                  "php-fpm: pool www\x00",
		"/proc/13/comm":                     "php-fpm8.2\n",
		"/proc/13/cmdline":                  "php-fpm: pool shop\x00",
		"/var/log/php-fpm/error.log": "[" + ts(time.Minute) + "] WARNING: [pool shop] child 13, script '/srv/shop/cart.php' (request: \"GET /cart.php\") executing too slow (5.6 sec), logging\n" +
			"[" + ts(time.Minute) + "] ERROR: failed to ptrace(ATTACH) child 13: Operation not permitted (1)\n",
		"/var/log/php8.2-fpm.log": "[" + ts(72*time.Hour) + "] WARNING: [pool shop] server reached pm.max_children setting (1), consider raising it\n" +
			"[" + ts(time.Minute) + "] WARNING: [pool www] server reached pm.max_children setting (2), consider raising it\n",
		"/var/log/php-fpm/www-slow.log": "\n[" + ts(48*time.Hour) + "]  [pool www] pid 7\nscript_filename = /var/www/old.php\n[0x1] sleep() /var/www/old.php:2\n" +
			"\n[" + ts(2*time.Minute) + "]  [pool www] pid 11\nscript_filename = /var/www/shop/checkout.php\n[0x1] sleep() /var/www/shop/checkout.php:3\n" +
			"\n[" + ts(time.Minute) + "]  [pool www] pid 12\nscript_filename = /var/www/shop/checkout.php\n[0x1] sleep() /var/www/shop/checkout.php:3\n" +
			"\n[" + ts(time.Minute) + "]  [pool www] pid 12\nscript_filename = /var/www/shop/index.php\n",
	}, nil)
	f := collectPHPFPM(context.Background(), env)
	if len(f.Records) != 2 {
		t.Fatalf("records: %+v", f.Records)
	}
	shop, www := f.Records[0].Fields, f.Records[1].Fields
	if www["pool"] != "www" || www["workers"] != 2 || www["saturated"] != true || www["max_children_hits"] != 1 {
		t.Errorf("www: %v", www)
	}
	if www["slow_requests"] != 3 || www["slow_scripts"] != "/var/www/shop/checkout.php (2 slow request(s)), /var/www/shop/index.php (1 slow request(s))" {
		t.Errorf("slow log: %v %v", www["slow_requests"], www["slow_scripts"])
	}
	// static pool at max is normal; its warning is 3 days old
	if shop["saturated"] != false || shop["max_children_hits"] != 0 {
		t.Errorf("shop: %v", shop)
	}
	// no slowlog for shop: the main log's "executing too slow" names the script
	if shop["slow_scripts"] != "/srv/shop/cart.php (1 slow request(s))" {
		t.Errorf("shop slow: %v", shop["slow_scripts"])
	}
}
