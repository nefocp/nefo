#!/usr/bin/env bash
# seed.sh: the sample data of the public demo, put into a
# THROWAWAY Nefo test container. Never run it on a real server: it installs
# software, creates websites, rewrites /etc/hosts and the hostname, and
# writes made-up history into the panel's database.
#
# The container: Ubuntu 24.04 with systemd, the released Nefo running as
# the unit "paneltest" on 127.0.0.1:8080 with entrance "dev", the admin
# password in /root/paneltest/password (the project's sandbox layout), at
# least 1000 MB of memory (Docker apps and Compose), and these files next to
# this script copied in as /root/fakedns.py. Then:
#   docker exec -i CONTAINER bash -s < web/scripts/demo/seed.sh
# and record with web/scripts/demo/record.mjs (see RELEASING.md).
#
# Every sample name is an example.com name and every outside address a
# documentation address. The DNS providers are fakes inside the container
# (fakedns.py in its own network namespace): no real account is reached.
[ -f /.dockerenv ] || { echo "not in a container: refusing to run"; exit 1; }
[ "$(hostname)" = sandbox ] || [ "${NEFO_DEMO_SEED:-}" = yes ] || { echo "not the test container (hostname sandbox): refusing to run"; exit 1; }
[ -e /etc/nefo ] && [ ! -d /root/paneltest ] && { echo "this looks like a real install: refusing to run"; exit 1; }
set -u

T=${PANEL_DATA:-/root/paneltest}
B=${PANEL_API:-http://127.0.0.1:8080/dev/api}
J=$T/demo-cookies
FAILED=0
api() {
  local out
  if [ -n "${3:-}" ]; then
    out=$(curl -s -b "$J" -c "$J" -X "$1" -H 'X-Requested-With: panel' -H 'Content-Type: application/json' -d "$3" -w '\n%{http_code}' "$B/$2")
  else
    out=$(curl -s -b "$J" -c "$J" -X "$1" -H 'X-Requested-With: panel' -w '\n%{http_code}' "$B/$2")
  fi
  CODE=$(printf '%s' "$out" | tail -n1)
  BODY=$(printf '%s' "$out" | sed '$d')
}
j() { printf '%s' "$BODY" | python3 -c 'import sys,json; d=json.load(sys.stdin); print(eval(sys.argv[1]))' "$1" 2>/dev/null; }
ok() { # ok DESCRIPTION CODE...: PASS when $CODE is one of the codes
  local d=$1; shift
  for c in "$@"; do [ "$CODE" = "$c" ] && { echo "PASS  $d"; return 0; }; done
  echo "FAIL  $d ($CODE $(printf '%s' "$BODY" | head -c 300))"; FAILED=1; return 1
}
login() {
  api POST auth/login "{\"username\":\"admin\",\"password\":\"$(cat $T/password)\"}"
  [ "$CODE" = 200 ] || { echo "login failed: $CODE $BODY"; exit 1; }
}
job() { # job DESCRIPTION: waits for the job in $BODY ({...} or {"job": {...}})
  local id st=none
  id=$(printf '%s' "$BODY" | python3 -c 'import sys,json; d=json.load(sys.stdin); print((d.get("job") or d).get("id",""))' 2>/dev/null)
  if [ -z "$id" ]; then echo "FAIL  $1 (no job: $CODE $(printf '%s' "$BODY" | head -c 300))"; FAILED=1; return 1; fi
  for _ in $(seq 1 1200); do
    api GET "jobs/$id"; st=$(j 'd["status"]')
    [ "$st" != running ] && break
    sleep 1
  done
  if [ "$st" = succeeded ]; then echo "PASS  $1"; return 0; fi
  echo "FAIL  $1 ($st)"; j '"\n".join("    | " + l for l in d["log"][-15:])'; FAILED=1; return 1
}
restart_panel() {
  systemctl restart paneltest
  for _ in $(seq 1 60); do curl -s -o /dev/null http://127.0.0.1:8080/dev/ && break; sleep 0.5; done
  sleep 2; login
}
login

DOMAINS="example.com www.example.com blog.example.com shop.example.com docs.example.com status.example.com staging.example.com tools.example.com"
echo "== the sample domains point at this container (nothing goes to the real example.com)"
grep -q 'nefo demo' /etc/hosts || echo "127.0.0.1 $DOMAINS # nefo demo" >> /etc/hosts

echo "== web server, PHP, MariaDB"
api POST web/install '{"server":"nginx"}'; job "Nginx and PHP"
api GET web/status; PHPV=$(j 'd.get("default_php") or d["php"][0]["version"]'); echo "  PHP $PHPV"
api POST db/install '{}'; job "MariaDB"

echo "== a sample CA, trusted inside this container only"
mkdir -p /root/ca && cd /root/ca
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.crt -days 3650 -subj "/CN=Example Sample CA" 2>/dev/null
cp ca.crt /usr/local/share/ca-certificates/example-sample-ca.crt && update-ca-certificates >/dev/null 2>&1
cert() { # cert SITE_ID DAYS NAME...
  local id=$1 days=$2; shift 2
  local d=$1 san="" n body
  for n in "$@"; do san="${san:+$san,}DNS:$n"; done
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$d.key" -out "$d.csr" -subj "/CN=$d" 2>/dev/null
  printf 'subjectAltName=%s\n' "$san" > "$d.ext"
  openssl x509 -req -in "$d.csr" -CA ca.crt -CAkey ca.key -CAcreateserial -days "$days" -out "$d.crt" -extfile "$d.ext" 2>/dev/null
  body=$(python3 -c 'import json,sys; print(json.dumps({"cert": open(sys.argv[1]).read(), "key": open(sys.argv[2]).read()}))' "$d.crt" "$d.key")
  api POST "sites/$id/certificate" "$body"; ok "certificate for $d" 200
}
site() { # site JSON NOTE: creates a site, leaves its id in SID and its user in SU
  api POST sites "$1"; ok "site $(printf '%s' "$1" | python3 -c 'import sys,json; print(json.load(sys.stdin)["domain"])')" 201
  SID=$(j 'd["id"]'); SU=$(j 'd["sys_user"]')
  [ -n "${2:-}" ] && api PUT "sites/$SID/note" "{\"note\":\"$2\"}"
}

echo "== websites"
site "{\"domain\":\"example.com\",\"aliases\":[\"www.example.com\"],\"php_version\":\"$PHPV\"}" "Company website"
MAIN=$SID MAINU=$SU
cert "$SID" 78 example.com www.example.com
site "{\"domain\":\"blog.example.com\",\"aliases\":[],\"php_version\":\"$PHPV\"}" "WordPress blog"
BLOG=$SID
cert "$SID" 64 blog.example.com
site "{\"domain\":\"shop.example.com\",\"aliases\":[],\"php_version\":\"$PHPV\"}" "Online store"
SHOP=$SID SHOPU=$SU
cert "$SID" 51 shop.example.com
site '{"domain":"docs.example.com","aliases":[],"php_version":""}' "Static documentation"
DOCS=$SID DOCSU=$SU
cert "$SID" 85 docs.example.com
site '{"domain":"status.example.com","aliases":[],"proxy_port":3001}' "Status page (a program on port 3001)"
STATUS=$SID
cert "$SID" 70 status.example.com
site "{\"domain\":\"staging.example.com\",\"aliases\":[],\"php_version\":\"$PHPV\"}" "Test copy"
STAGING=$SID
cd /root

echo "== website files"
W=/var/www/example.com/public
mkdir -p $W/assets/css $W/assets/js $W/assets/img $W/contact
cat > $W/index.php <<'PHP'
<?php
// Example Ltd: the company website.
$title = 'Example Ltd';
require __DIR__ . '/inc/header.php';
?>
<main>
  <h1>Welcome to <?= htmlspecialchars($title) ?></h1>
  <p>We build friendly things for the web.</p>
</main>
<?php require __DIR__ . '/inc/footer.php';
PHP
mkdir -p $W/inc
printf '<!doctype html>\n<html lang="en">\n<head><meta charset="utf-8"><title><?= $title ?></title>\n<link rel="stylesheet" href="/assets/css/style.css"></head>\n<body>\n' > $W/inc/header.php
printf '<footer>&copy; Example Ltd</footer>\n<script src="/assets/js/app.js"></script>\n</body>\n</html>\n' > $W/inc/footer.php
printf '<!doctype html>\n<title>About us</title>\n<h1>About Example Ltd</h1>\n<p>A small team since 2014.</p>\n' > $W/about.html
printf '<?php\n// The contact form.\nif ($_SERVER["REQUEST_METHOD"] === "POST") {\n    echo "Thank you!";\n}\n' > $W/contact/index.php
printf ':root { --brand: #0f766e; }\nbody { font-family: system-ui, sans-serif; margin: 0; color: #0f172a; }\nh1 { color: var(--brand); }\nfooter { padding: 2rem; color: #64748b; }\n' > $W/assets/css/style.css
printf 'document.addEventListener("DOMContentLoaded", () => {\n  console.log("Example Ltd");\n});\n' > $W/assets/js/app.js
printf 'User-agent: *\nAllow: /\nSitemap: https://example.com/sitemap.xml\n' > $W/robots.txt
python3 - "$W" <<'PY'
import struct, sys, zlib
def png(path, w, h, rgb):
    raw = b"".join(b"\x00" + bytes(rgb) * w for _ in range(h))
    def chunk(t, d): return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
    open(path, "wb").write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b""))
d = sys.argv[1]
png(d + "/assets/img/logo.png", 240, 80, (15, 118, 110))
png(d + "/assets/img/hero.png", 1200, 600, (45, 212, 191))
png(d + "/assets/img/team.png", 800, 500, (99, 102, 241))
PY
head -c 180000 /dev/zero | gzip -1 > $W/assets/site-archive-2025.tar.gz
chown -R "$MAINU:$MAINU" $W
printf '<?php\nfunction wait_for_the_payment_api() { sleep(4); }\nwait_for_the_payment_api();\necho "done";\n' > /var/www/shop.example.com/public/checkout.php
echo '<?php echo "Example Shop";' > /var/www/shop.example.com/public/index.php
chown "$SHOPU:$SHOPU" /var/www/shop.example.com/public/*.php
mkdir -p /var/www/docs.example.com/public/guide
printf '<!doctype html>\n<title>Docs</title>\n<h1>Documentation</h1>\n<a href="guide/">Getting started</a>\n' > /var/www/docs.example.com/public/index.html
printf '<!doctype html>\n<title>Getting started</title>\n<h1>Getting started</h1>\n' > /var/www/docs.example.com/public/guide/index.html
chown -R "$DOCSU:$DOCSU" /var/www/docs.example.com/public

echo "== WordPress on the blog"
api POST "sites/$BLOG/wordpress" '{"title":"Example Blog","admin_user":"editor","admin_email":"editor@example.com","admin_password":"Sample-password-2026"}'
job "WordPress on blog.example.com"

echo "== databases"
api POST databases "{\"name\":\"shop\",\"site_id\":$SHOP}"; ok "database shop" 201
mariadb shop -e "CREATE TABLE products (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(120), price DECIMAL(10,2), stock INT);
CREATE TABLE customers (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(120), email VARCHAR(160), created_at DATETIME);
CREATE TABLE orders (id INT PRIMARY KEY AUTO_INCREMENT, customer_id INT, total DECIMAL(10,2), status VARCHAR(20), created_at DATETIME, KEY (customer_id));
INSERT INTO products (name, price, stock) VALUES ('Blue mug', 9.50, 120), ('Notebook', 4.20, 300), ('T-shirt', 18.00, 75), ('Sticker pack', 3.00, 900);
INSERT INTO customers (name, email, created_at) VALUES ('Ann Example', 'ann@example.com', NOW()), ('Bob Example', 'bob@example.net', NOW());
INSERT INTO orders (customer_id, total, status, created_at) VALUES (1, 27.50, 'paid', NOW()), (2, 9.50, 'shipped', NOW()), (1, 4.20, 'new', NOW());"
api POST databases '{"name":"analytics"}'; ok "database analytics" 201
mariadb analytics -e "CREATE TABLE pageviews (id BIGINT PRIMARY KEY AUTO_INCREMENT, path VARCHAR(255), at DATETIME); INSERT INTO pageviews (path, at) VALUES ('/', NOW()), ('/about', NOW());"
api POST databases '{"name":"old_forum"}'; OLDDB=$(j 'd["id"]')
mariadb old_forum -e "CREATE TABLE posts (id INT PRIMARY KEY, body TEXT); INSERT INTO posts VALUES (1, 'hello');"
api DELETE "databases/$OLDDB" '{"confirm":"old_forum"}'; job "old_forum deleted (a copy kept)"
api PUT db/deleted/settings '{"days":14}'; ok "deleted databases kept 14 days" 200

echo "== PHP slow log on the shop, one slow request"
api PUT "sites/$SHOP/php-slowlog" '{"slowlog":2,"terminate":30}'; ok "slow log 2 s" 200
sleep 2; curl -s -m 20 -H 'Host: shop.example.com' http://127.0.0.1/checkout.php >/dev/null

echo "== programs"
cat > /usr/local/bin/status-page.py <<'PY'
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        b = b"<!doctype html><title>Status</title><h1>All systems operational</h1>"
        self.send_response(200); self.send_header("Content-Type", "text/html"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
PY
printf 'import time\nwhile True:\n    print("queue: 0 jobs waiting", flush=True)\n    time.sleep(60)\n' > /usr/local/bin/queue-worker.py
chmod 755 /usr/local/bin/status-page.py /usr/local/bin/queue-worker.py
# The website status.example.com proxies to port 3001: the program's port is the site's own.
api POST daemons "{\"name\":\"status-page\",\"site_id\":$STATUS,\"command\":\"python3 -u /usr/local/bin/status-page.py 3001\"}"; ok "program status-page" 200 201
api POST daemons "{\"name\":\"queue-worker\",\"site_id\":$SHOP,\"command\":\"python3 -u /usr/local/bin/queue-worker.py\"}"; ok "program queue-worker" 200 201

echo "== SFTP, page cache, monitoring of websites"
api PUT "sites/$MAIN/sftp" '{"enabled":true,"generate_password":true}'; ok "SFTP example.com" 200
api PUT "sites/$BLOG/sftp" '{"enabled":true,"generate_password":true}'; ok "SFTP blog" 200
api PUT "sites/$MAIN/page-cache" '{"enabled":true}'; ok "page cache example.com" 200
for id in $MAIN $BLOG $SHOP $STATUS; do
  api PUT "sites/$id/monitor" '{"enabled":true,"interval":5,"path":"/","keyword":"","strict_4xx":false}'; ok "monitor site $id" 200
done

echo "== password-protected folders and redirect rules"
mkdir -p $W/admin && printf '<?php\n// The office pages (password-protected).\necho "Office";\n' > $W/admin/index.php && chown -R "$MAINU:$MAINU" $W/admin
api PUT "sites/$MAIN/protect" '{"paths":[{"path":"/admin","except":[],"users":[{"name":"ann","password":"Sample-password-2026"},{"name":"bob","password":"Sample-password-2027"}]}]}'; ok "example.com: /admin/ for ann and bob" 200
api PUT "sites/$BLOG/protect" '{"paths":[{"path":"/wp-admin","except":["/wp-admin/admin-ajax.php"],"users":[{"name":"editor","password":"Sample-password-2026"}]}]}'; ok "blog: /wp-admin/ protected, admin-ajax.php open" 200
api PUT "sites/$MAIN/redirects" '{"rules":[
 {"from":"/old-page","to":"/about.html","code":301},
 {"from":"/news","prefix":true,"rest":true,"to":"https://blog.example.com","code":301},
 {"from":"/sale","to":"https://shop.example.com/?ref=sale","code":302,"keep_query":false},
 {"from":"/","prefix":true,"rest":true,"host":"www.example.com","to":"https://example.com","code":301}
]}'; ok "example.com: four redirect rules" 200
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' -H 'Host: example.com' http://127.0.0.1/news/2026/launch | grep -q '^301 https://blog.example.com/2026/launch' && echo "PASS  /news/… redirects with the rest of the path" || { echo "FAIL  /news/… redirect"; FAILED=1; }
curl -s -o /dev/null -w '%{http_code}\n' -H 'Host: example.com' http://127.0.0.1/admin/ | grep -q '^401' && echo "PASS  /admin/ asks for a password" || { echo "FAIL  /admin/ not protected"; FAILED=1; }

echo "== cron"
api POST cron '{"name":"WordPress cron","schedule":"*/15 * * * *","command":"curl -s https://blog.example.com/wp-cron.php > /dev/null","run_as":"root","enabled":true}'; ok "cron 1" 200
api POST cron '{"name":"Clean temporary files","schedule":"30 3 * * *","command":"find /tmp -type f -mtime +7 -delete","run_as":"root","enabled":true}'; ok "cron 2" 200; CRON2=$(j 'd["id"]')
api POST cron '{"name":"Monthly sales report","schedule":"0 6 1 * *","command":"php /var/www/shop.example.com/report.php","run_as":"root","enabled":false}'; ok "cron 3" 200
api POST "cron/$CRON2/run" '{}'; job "cron run"
# every 10 seconds (a systemd timer): one line in its log each run
api POST cron '{"name":"Queue heartbeat","schedule":"@every 10s","command":"date +\"%F %T queue: 0 jobs waiting\"","run_as":"root","enabled":true}'; ok "cron every 10 seconds" 200

echo "== security: firewall, fail2ban, website jails, a port forward, country blocking, malware schedule, SSH key"
mkdir -p /var/lib/panel-geoip && chmod 755 /var/lib/panel-geoip
python3 - <<'PY'
# Made-up country data in the DB-IP format the panel reads (no download).
import gzip, ipaddress, json, datetime
real = """AD AE AF AG AI AL AM AO AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BW BY BZ CA CD CF CG CH
CI CK CL CM CN CO CR CU CV CW CY CZ DE DJ DK DM DO DZ EC EE EG ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM
GN GP GQ GR GT GU GW GY HK HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB
LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO
NP NR NU NZ OM PA PE PF PG PH PK PL PM PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SI SK SL SM SN SO SR SS ST SV
SX SY SZ TC TD TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW""".split()
fixed4 = [("198.51.100.0", "198.51.100.255", "AQ"), ("203.0.113.0", "203.0.113.255", "VN"), ("10.0.0.0", "10.255.255.255", "ZZ"), ("127.0.0.0", "127.255.255.255", "ZZ"), ("192.0.2.0", "192.0.2.255", "ZZ")]
fixed6 = [("2001:db8:5::", "2001:db8:5:ffff:ffff:ffff:ffff:ffff", "AQ")]
def fill(lo, hi, fixed, n, ver):
    out, fx = [], sorted((int(ipaddress.ip_address(a)), int(ipaddress.ip_address(b)), c) for a, b, c in fixed)
    step, cur, i = (hi - lo) // n, lo, 0
    for flo, fhi, c in fx + [(hi + 1, hi + 1, None)]:
        while cur < flo:
            h = min(cur + step - 1, flo - 1); out.append((cur, h, real[i % len(real)])); i += 1; cur = h + 1
        if c: out.append((flo, fhi, c)); cur = fhi + 1
    f = ipaddress.IPv4Address if ver == 4 else ipaddress.IPv6Address
    return [f"{f(a)},{f(b)},{c}" for a, b, c in out]
lines = fill(0, 2**32 - 1, fixed4, 60000, 4) + fill(0, 2**128 - 1, fixed6, 60000, 6)
with gzip.open("/var/lib/panel-geoip/dbip-country-lite.csv.gz", "wt") as f: f.write("\n".join(lines) + "\n")
now = datetime.datetime.now(datetime.timezone.utc)
json.dump({"csv": {"month": now.strftime("%Y-%m"), "format": "csv", "fetched": now.strftime("%Y-%m-%dT%H:%M:%SZ"), "tried": now.strftime("%Y-%m-%dT%H:%M:%SZ")}}, open("/var/lib/panel-geoip/dbip.json", "w"))
PY
chmod 644 /var/lib/panel-geoip/*
api POST security/fail2ban/install '{}'; job "fail2ban"
api PUT security/fail2ban/web '{"wordpress":{"on":true,"maxretry":5,"findtime":10,"bantime":30},"scan":{"on":true,"maxretry":4,"findtime":10,"bantime":30},"auth":{"on":false,"maxretry":10,"findtime":10,"bantime":60},"ignore":["203.0.113.9"]}'
[ "$CODE" = 202 ] && job "website jails" || ok "website jails" 200
api POST security/firewall/enable '{}'; ok "firewall on" 200
api POST security/firewall/rules '{"action":"allow","port":"3306","proto":"tcp","from":"198.51.100.0/24","comment":"Office: MariaDB"}'; ok "firewall rule 3306" 200
api POST security/firewall/rules '{"action":"deny","port":"22","proto":"tcp","from":"198.51.100.66","comment":"Brute-force source"}'; ok "firewall rule deny" 200
mkdir -p /tmp/w1 && echo "metrics" > /tmp/w1/index.html
systemd-run --quiet --unit web8001 --working-directory /tmp/w1 python3 -m http.server 8001 --bind :: >/dev/null 2>&1; sleep 1.5
api POST security/forwards '{"proto":"tcp","port":8085,"to_port":8001,"comment":"Metrics exporter","confirm":true}'; ok "port forward" 200
api PUT security/country '{"mode":"block","countries":["AQ","KP"],"web":true,"custom":""}'
[ "$CODE" = 202 ] && job "country block" || ok "country block" 200
api PUT malware/schedule '{"on":true,"frequency":"weekly","weekday":3,"hour":4,"alert":true,"clamav":false}'; ok "malware schedule" 200
ssh-keygen -q -t ed25519 -N '' -C 'admin@laptop' -f /root/demo-key >/dev/null 2>&1
api POST security/ssh/keys "$(python3 -c 'import json; print(json.dumps({"user":"root","key":open("/root/demo-key.pub").read().strip()}))')"; ok "SSH key" 200
api POST "sites/$MAIN/scan" '{}'; job "malware scan of example.com"
for i in 1 2 3; do curl -s -o /dev/null -H 'Host: blog.example.com' -d 'log=admin&pwd=wrong' http://127.0.0.1/wp-login.php; done

echo "== backups"
for t in example.com blog.example.com; do
  api POST backups "{\"kind\":\"site\",\"target\":\"$t\",\"remote\":false}"; job "backup of $t"
done
api GET databases; WPDB=$(j '[x["name"] for x in d["databases"] if x["name"].startswith("wp")][0]')
for d in shop "$WPDB"; do
  api POST backups "{\"kind\":\"database\",\"target\":\"$d\",\"remote\":false}"; job "backup of database $d"
done
api POST backups/schedules '{"kind":"site","target":"example.com","frequency":"daily","hour":3,"weekday":0,"keep":7,"remote":false}'; ok "schedule example.com" 201 200
api POST backups/schedules '{"kind":"site","target":"blog.example.com","frequency":"daily","hour":3,"weekday":0,"keep":7,"remote":false}'; ok "schedule blog" 201 200
api POST backups/schedules '{"kind":"database","target":"*","frequency":"hourly","every_hours":6,"hour":0,"weekday":0,"keep":12,"remote":false}'; ok "schedule all databases" 201 200
api POST backups '{"kind":"panel"}'; job "panel backup"

echo "== alerts, history, API key"
api PUT system/history/retention '{"days":30}'; ok "history 30 days" 200
api GET alerts
A2=$(printf '%s' "$BODY" | python3 -c 'import sys,json; d=json.load(sys.stdin); d.update({"webhook_url":"https://hooks.example.com/nefo","webhook_http":False,"report":True,"report_hour":8,"report_channels":["webhook"]}); print(json.dumps(d))')
api PUT alerts "$A2"; ok "alerts with the daily report" 200
api POST settings/api-keys "{\"name\":\"Uptime dashboard\",\"access\":\"read\",\"addresses\":[],\"expires_days\":0,\"password\":\"$(cat $T/password)\"}"; ok "read-only API key" 201 200

echo "== Redis, with an access for the blog"
api POST software/redis/install '{}'; job "Redis"
api POST redis/access "{\"site_id\":$BLOG}"; ok "Redis access for the blog" 201 200

echo "== DNS providers (fake APIs in the network namespace fk)"
CFTOK=sampleCloudflareToken0000000000000000000a
DOTOK=dop_v1_sample00000000000000000000000000000000000000000000000000000000
ip netns add fk 2>/dev/null; ip link add veth-f type veth peer name veth-k 2>/dev/null; ip link set veth-k netns fk 2>/dev/null
ip addr replace 192.0.2.1/24 dev veth-f; ip link set veth-f up
ip netns exec fk ip addr replace 192.0.2.2/24 dev veth-k; ip netns exec fk ip link set veth-k up; ip netns exec fk ip link set lo up
mkdir -p /root/fake && cd /root/fake
printf '{"cf": {"main": "%s"}, "do": {"shop": "%s"}}\n' "$CFTOK" "$DOTOK" > tokens.json; chmod 600 tokens.json
openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -days 30 -subj "/CN=Example fake API CA" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -keyout api.key -out api.csr -subj "/CN=api.cloudflare.com" 2>/dev/null
printf 'subjectAltName=DNS:api.cloudflare.com,DNS:api.digitalocean.com\nbasicConstraints=CA:FALSE\nkeyUsage=digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' > ext.cnf
openssl x509 -req -in api.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out api.crt -days 30 -extfile ext.cnf 2>/dev/null
cp ca.crt /usr/local/share/ca-certificates/example-fake-api-ca.crt && update-ca-certificates >/dev/null 2>&1
grep -q api.cloudflare.com /etc/hosts || echo "192.0.2.2 api.cloudflare.com api.digitalocean.com" >> /etc/hosts
systemd-run --quiet --unit=dnsfake --working-directory=/root/fake ip netns exec fk python3 /root/fakedns.py
cd /root; sleep 1.5; restart_panel
api POST settings/dns-providers "{\"provider\":\"cloudflare\",\"label\":\"Main\",\"credentials\":{\"token\":\"$CFTOK\"}}"; ok "Cloudflare account" 201
api POST settings/dns-providers "{\"provider\":\"digitalocean\",\"label\":\"Shop\",\"credentials\":{\"token\":\"$DOTOK\"}}"; ok "DigitalOcean account" 201
api GET dns/zones; ZONE=$(j '[z["id"] for z in d.get("zones", []) if z["name"]=="example.com"][0]')
echo "  zone example.com: $ZONE"
if [ -n "$ZONE" ]; then
  for n in blog shop docs status staging tools; do
    api POST "dns/zones/$ZONE/records" "{\"type\":\"A\",\"name\":\"$n\",\"content\":\"203.0.113.10\",\"proxied\":false,\"ttl\":1}"; ok "A record $n" 201
  done
  api POST "dns/zones/$ZONE/records" '{"type":"AAAA","name":"@","content":"2001:db8::10","proxied":true,"ttl":1}'; ok "AAAA record" 201
fi

echo "== Docker (vfs storage in this container), an App store app, a Compose project"
install -d -m 755 /etc/docker
echo '{"storage-driver": "vfs", "features": {"containerd-snapshotter": false}}' > /etc/docker/daemon.json
api POST software/docker/install '{}'; job "Docker"
api POST apps/it-tools/install '{"domain":"tools.example.com","admin_email":"admin@example.com"}'; job "IT-Tools on tools.example.com"
YAML='services:
  redis:
    image: redis:7-alpine
    restart: unless-stopped
  worker:
    image: alpine:3.20
    command: ["sh", "-c", "while true; do sleep 3600; done"]
    restart: unless-stopped
'
api POST docker/compose "$(python3 -c 'import json,sys; print(json.dumps({"name":"queue","yaml":sys.argv[1]}))' "$YAML")"; job "Compose project queue"
api GET docker/compose/queue; ok "compose project saved and started" 200
docker pull -q traefik/whoami:v1.10 >/dev/null 2>&1 && docker create --name whoami-old traefik/whoami:v1.10 >/dev/null 2>&1 && echo "PASS  a stopped container"

echo "== Docker networks, a volume, a private registry (saved only: nothing contacts it)"
api POST docker/networks '{"name":"backend","subnet":"172.30.0.0/24","gateway":"172.30.0.1","internal":false}'; ok "network backend" 201
api POST docker/networks/backend/connect '{"container":"panel-queue-redis-1","alias":"cache"}'; ok "the queue's redis on backend, alias cache" 200
api POST docker/networks '{"name":"jobs-internal","subnet":"172.30.1.0/24","gateway":"","internal":true}'; ok "internal network jobs-internal" 201
api POST docker/networks/jobs-internal/connect '{"container":"panel-queue-worker-1","alias":"worker"}'; ok "the queue's worker on jobs-internal" 200
api POST docker/volumes '{"name":"cache-data"}'; ok "volume cache-data" 201
# A made-up account: saving does not sign in (only the Test button would).
api POST docker/registries '{"host":"ghcr.io","username":"example-bot","secret":"ghp_SampleTokenNotReal000000000000a7f3"}'; ok "registry ghcr.io saved" 201

echo "== a week of monitoring history, uptime checks and visits (made-up values)"
python3 - "$T/nefo.db" "$MAIN $BLOG $SHOP $STATUS" <<'PY'
import math, random, sqlite3, sys, time
random.seed(7)
db = sqlite3.connect(sys.argv[1], timeout=30)
now = int(time.time()) // 60 * 60
rows = []
for i in range(7 * 1440, 1, -1):
    ts = now - i * 60
    hour = (ts % 86400) / 3600 + 7
    day = 0.5 - 0.5 * math.cos((hour - 4) / 24 * 2 * math.pi)
    spike = 22 if random.random() < 0.004 else 0
    cpu = 4 + 15 * day + random.uniform(-2, 3) + spike
    mem = 46 + 7 * day + random.uniform(-1, 1)
    disk = 31.5 + (7 * 1440 - i) / (7 * 1440) * 0.9
    load1 = max(0.02, cpu / 100 * 2 * 1.3 + random.uniform(-0.05, 0.08))
    rx = (60 + 220 * day) * 1024 * random.uniform(0.8, 1.25)
    tx = (180 + 1300 * day) * 1024 * random.uniform(0.75, 1.3)
    rd = (20 + 200 * day) * 1024 * random.uniform(0.5, 1.5)
    wr = (90 + 500 * day) * 1024 * random.uniform(0.5, 1.5)
    rows.append((ts, cpu, mem, disk, load1, rx, tx, 60, rd, wr, rd / 8192, wr / 6144, max(0, 0.3 + 1.2 * day + random.uniform(-0.3, 0.4)), 0, 0))
db.executemany("INSERT OR REPLACE INTO metrics (ts, cpu, mem, disk, load1, net_rx, net_tx, span, disk_rd, disk_wr, disk_rio, disk_wio, iowait, swap_used, swap_total) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", rows)
checks = []
for sid in sys.argv[2].split():
    sid = int(sid)
    for i in range(7 * 288, 1, -1):
        ts = now - i * 300
        down = sid == int(sys.argv[2].split()[2]) and 2000 < i < 2004
        checks.append((sid, ts, 0 if down else 1, 502 if down else 200, 0 if down else int(random.uniform(40, 160)), "HTTP 502" if down else ""))
db.executemany("INSERT OR IGNORE INTO uptime_checks (site_id, ts, ok, code, ms, error) VALUES (?,?,?,?,?,?)", checks)
db.commit()
print("  metric rows:", db.execute("SELECT COUNT(*) FROM metrics").fetchone()[0], "uptime rows:", db.execute("SELECT COUNT(*) FROM uptime_checks").fetchone()[0])
PY
python3 - <<'PY'
# Access logs for the traffic statistics: 30 days of made-up visits from
# documentation addresses, in the web server's combined format.
import random, time, os
random.seed(11)
pages = {"example.com": ["/", "/about.html", "/contact/", "/assets/css/style.css", "/assets/js/app.js", "/assets/img/hero.png", "/robots.txt", "/wp-login.php"],
         "blog.example.com": ["/", "/2026/11/hello-world/", "/category/news/", "/feed/", "/wp-content/themes/twentytwentyfive/style.css", "/wp-login.php", "/xmlrpc.php"],
         "shop.example.com": ["/", "/checkout.php", "/products/blue-mug", "/cart", "/.env"]}
agents = ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36",
          "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
          "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_6) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15",
          "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
          "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
          "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)"]
refs = ["-", "-", "https://www.google.com/", "https://duckduckgo.com/", "https://news.example.net/"]
ips = ["198.51.100.%d" % i for i in range(2, 90)] + ["203.0.113.%d" % i for i in range(20, 60)] + ["2001:db8:%x::%x" % (i, i * 3) for i in range(1, 20)]
now = time.time()
for dom, paths in pages.items():
    scale = {"example.com": 1.0, "blog.example.com": 1.6, "shop.example.com": 0.7}[dom]
    lines = []
    for day in range(30, -1, -1):
        n = int((260 + 120 * random.random()) * scale * (1.15 if day % 7 in (1, 2, 3) else 0.85))
        for _ in range(n):
            ts = now - day * 86400 - random.uniform(0, 86400 if day else (now % 86400))
            p = random.choice(paths)
            st = 200
            if p in ("/wp-login.php", "/xmlrpc.php", "/.env"): st = random.choice([403, 404, 404])
            elif random.random() < 0.03: st = 404
            elif random.random() < 0.01: st = 500
            size = random.randint(800, 48000) if st == 200 else 162
            lines.append((ts, '%s - - [%s] "GET %s HTTP/1.1" %d %d "%s" "%s"' % (random.choice(ips), time.strftime("%d/%b/%Y:%H:%M:%S +0000", time.gmtime(ts)), p, st, size, random.choice(refs), random.choice(agents))))
    lines.sort()
    with open("/var/log/nginx/%s.access.log" % dom, "a") as f:
        f.write("\n".join(l for _, l in lines) + "\n")
    print("  %s: %d requests" % (dom, len(lines)))
PY

echo "== sample Redis keys"
api GET redis/password; RP=$(j 'd.get("password","")')
R() { REDISCLI_AUTH="$RP" redis-cli --no-auth-warning -s /run/redis/redis-server.sock "$@" >/dev/null; }
R -n 0 SET site:example.com:homepage '<html>cached homepage</html>' EX 86400
R -n 0 HSET session:7f3a user_id 12 cart_items 3 locale en
R -n 0 EXPIRE session:7f3a 3600
R -n 0 INCRBY stats:visits:today 4821
R -n 0 LPUSH queue:emails '{"to":"ann@example.com","template":"order_shipped"}' '{"to":"bob@example.net","template":"welcome"}'
R -n 0 SADD tags:popular coffee mugs notebooks
R -n 0 ZADD leaderboard 120 ann 95 bob 87 chris
R -n 0 SET rate:198.51.100.23 7 EX 60
R -n 1 SET 'blog_example_com:wp:options:alloptions' 'a:120:{...}'
R -n 1 SET 'blog_example_com:wp:posts:42' 'O:7:"WP_Post":...'
echo "PASS  redis keys"
echo "== the host name of the sample server"
hostname web-01 && echo web-01 > /etc/hostname
restart_panel
# After the restart: the panel keeps its jobs in memory only, and the demo
# shows the logs of the jobs it recorded for its own jobs of the same kinds.
echo "== a few more jobs: the demo shows their logs for the same kinds of jobs"
api POST backups '{"kind":"site","target":"docs.example.com","remote":false}'; job "backup docs"
api POST cron/2/run '{}'; job "cron run"
api POST docker/compose/queue/restart '{}'; job "compose restart"
api POST wordpress/2/integrity '{}'; job "wp integrity"
api POST software/composer/install '{}'; job "composer"
api POST php/8.3/extensions/imagick '{}'; job "php imagick"
api POST sites/1/scan '{}'; job "malware scan"
api POST system/disk-usage '{}'; job "disk usage"
api POST security/check '{}'; ok "security check" 200

echo "== memory now"; free -m | head -2
[ "$FAILED" = 0 ] && echo "ALL PASSED" || echo "SOME FAILED"
