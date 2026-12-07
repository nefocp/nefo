#!/usr/bin/env python3
"""Fake Cloudflare and DigitalOcean DNS APIs for the demo's sample data
(seed.sh, in a throwaway container only). A copy of the dns2 e2e fake.

HTTPS on 0.0.0.0:443 with /root/fake/api.crt (from a CA made in the
container); seed.sh maps api.cloudflare.com and api.digitalocean.com to it in
the container's /etc/hosts. The panel binary is unchanged: it talks to its
usual https:// addresses. No real account is ever reached.

Shapes follow the published docs:
  Cloudflare  https://developers.cloudflare.com/api/resources/dns/subresources/records/
              https://developers.cloudflare.com/api/resources/zones/methods/list/
              https://developers.cloudflare.com/api/resources/user/subresources/tokens/methods/verify/
              https://developers.cloudflare.com/fundamentals/api/reference/errors/  (1000 Invalid API Token)
  DigitalOcean https://docs.digitalocean.com/reference/api/digitalocean/#tag/Domains
              https://docs.digitalocean.com/reference/api/digitalocean/#tag/Domain-Records

Test hooks (only reachable inside the sandbox): GET /_state, GET /_log,
POST /_revoke?who=NAME. The tokens come from /root/fake/tokens.json, written
by the test: {"cf": {"NAME": "TOKEN"}, "do": {"NAME": "TOKEN"}}. The request
log names the account, never the token.
"""
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

TOKENS = json.load(open('/root/fake/tokens.json'))
LOCK = threading.Lock()
LOG = []
REVOKED = set()


HEX_NEXT = [0]


def hexid():
    # Plain counters, not random ids: the demo's fixtures must not hold
    # anything that looks like a secret.
    HEX_NEXT[0] += 1
    return '%032x' % (0xd0000000 + HEX_NEXT[0])


def cf_rec(zone, typ, name, content, ttl=1, proxied=False, priority=None, data=None):
    r = {'id': hexid(), 'zone_id': zone['id'], 'zone_name': zone['name'], 'type': typ, 'name': name,
         'content': content, 'proxiable': typ in ('A', 'AAAA', 'CNAME'), 'proxied': proxied and typ in ('A', 'AAAA', 'CNAME'),
         'ttl': ttl, 'comment': None, 'tags': [], 'settings': {}, 'meta': {},
         'created_on': '2026-11-02T10:00:00.000000Z', 'modified_on': '2026-11-02T10:00:00.000000Z'}
    if priority is not None:
        r['priority'] = priority
    if data is not None:
        r['data'] = data
    return r


def cf_zone(name):
    return {'id': hexid(), 'name': name, 'status': 'active', 'paused': False, 'type': 'full',
            'name_servers': ['ada.ns.cloudflare.com', 'bob.ns.cloudflare.com'],
            'original_name_servers': [], 'plan': {'id': '0feeeeeeeeeeeeeeeeeeeeeeeeeeeeee', 'name': 'Free Website'},
            'account': {'id': '0000000000000000000000000000a001', 'name': 'Example account'}, 'records': []}


CF_ZONES = {}  # account name -> [zone]
com, net = cf_zone('example.com'), cf_zone('example.net')
com['records'] = [
    cf_rec(com, 'A', 'example.com', '203.0.113.10', proxied=True),
    cf_rec(com, 'CNAME', 'www.example.com', 'example.com', proxied=True),
    cf_rec(com, 'MX', 'example.com', 'mx1.mail.example.net', ttl=3600, priority=10),
    cf_rec(com, 'TXT', 'example.com', '"v=spf1 mx -all"', ttl=3600),
    cf_rec(com, 'CAA', 'example.com', '0 issue "letsencrypt.org"', ttl=3600,
           data={'flags': 0, 'tag': 'issue', 'value': 'letsencrypt.org'}),
]
net['records'] = [
    cf_rec(net, 'A', 'example.net', '203.0.113.20', ttl=3600),
    cf_rec(net, 'AAAA', 'example.net', '2001:db8::20', ttl=3600),
]
CF_ZONES['main'] = [com, net]
CF_ZONES['main2'] = CF_ZONES['main']  # the same Cloudflare account, a new token

DO_NEXT = [3352890]


def do_rec(typ, name, data, ttl=1800, priority=None, flags=None, tag=None):
    DO_NEXT[0] += 1
    return {'id': DO_NEXT[0], 'type': typ, 'name': name, 'data': data, 'priority': priority, 'port': None,
            'ttl': ttl, 'weight': None, 'flags': flags, 'tag': tag}


def do_domain(name, a):
    return {'name': name, 'ttl': 1800, 'zone_file': '', 'records': [
        do_rec('SOA', '@', '1800'),
        do_rec('NS', '@', 'ns1.digitalocean.com'), do_rec('NS', '@', 'ns2.digitalocean.com'),
        do_rec('NS', '@', 'ns3.digitalocean.com'),
        do_rec('A', '@', a, ttl=3600),
        do_rec('CNAME', 'www', '@', ttl=3600),
    ]}


DO_DOMAINS = {
    'shop': [do_domain('example.org', '198.51.100.4'), do_domain('example.io', '198.51.100.5')],
    'old': [do_domain('example.dev', '198.51.100.6')],
    'temp': [do_domain('example.app', '198.51.100.7')],
}
DO_DOMAINS['shop'][0]['records'].append(do_rec('MX', '@', 'mx.example.org', ttl=3600, priority=10))
DO_DOMAINS['mirror'] = [do_domain('example.net', '198.51.100.8')]  # also a zone at Cloudflare


def who(kind, auth):
    if not auth.startswith('Bearer '):
        return None
    tok = auth[len('Bearer '):]
    for name, t in TOKENS.get(kind, {}).items():
        if t == tok and (kind, name) not in REVOKED:
            return name
    return None


class H(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.0'
    server_version = 'fake'

    def log_message(self, *a):
        pass

    def send(self, code, obj=None):
        body = b'' if obj is None else json.dumps(obj).encode()
        self.send_response(code)
        if obj is not None:
            self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        if body:
            self.wfile.write(body)

    def body(self):
        n = int(self.headers.get('Content-Length') or 0)
        if n == 0:
            return {}
        try:
            return json.loads(self.rfile.read(n))
        except ValueError:
            return None

    def handle_any(self):
        u = urlsplit(self.path)
        q = {k: v[0] for k, v in parse_qs(u.query).items()}
        parts = [p for p in u.path.split('/') if p]
        with LOCK:
            if parts[:1] == ['_state']:
                return self.send(200, {'cf': {z['name']: z['records'] for zs in CF_ZONES.values() for z in zs},
                                       'do': {d['name']: d['records'] for ds in DO_DOMAINS.values() for d in ds}})
            if parts[:1] == ['_log']:
                return self.send(200, LOG)
            if parts[:1] == ['_revoke'] and self.command == 'POST':
                kind, name = q['who'].split(':')
                REVOKED.add((kind, name))
                return self.send(200, {'revoked': q['who']})
            if parts[:2] == ['client', 'v4']:
                acct = who('cf', self.headers.get('Authorization', ''))
                LOG.append('%s %s cf:%s ua=%s' % (self.command, u.path + ('?' + u.query if u.query else ''), acct, self.headers.get('User-Agent', '')))
                return self.cloudflare(acct, parts[2:], q)
            if parts[:1] == ['v2']:
                acct = who('do', self.headers.get('Authorization', ''))
                LOG.append('%s %s do:%s ua=%s' % (self.command, u.path + ('?' + u.query if u.query else ''), acct, self.headers.get('User-Agent', '')))
                return self.digitalocean(acct, parts[1:], q)
            return self.send(404, {'error': 'no such path'})

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = handle_any

    # ---- Cloudflare
    def cf_ok(self, result, info=None, code=200):
        out = {'success': True, 'errors': [], 'messages': [], 'result': result}
        if info:
            out['result_info'] = info
        return self.send(code, out)

    def cf_err(self, status, code, msg):
        return self.send(status, {'success': False, 'errors': [{'code': code, 'message': msg}], 'messages': [], 'result': None})

    def cf_page(self, items, q):
        per = max(1, min(int(q.get('per_page', 20)), 100 if 'dns_records' in self.path else 50))
        page = max(1, int(q.get('page', 1)))
        total = len(items)
        pages = max(1, (total + per - 1) // per)
        chunk = items[(page - 1) * per: page * per]
        return self.cf_ok(chunk, {'page': page, 'per_page': per, 'count': len(chunk), 'total_count': total, 'total_pages': pages})

    def cloudflare(self, acct, p, q):
        if acct is None:
            return self.cf_err(401, 1000, 'Invalid API Token')
        if p == ['user', 'tokens', 'verify']:
            return self.cf_ok({'id': 'ed17574386854bf78a67040be0a770b0', 'status': 'active'})
        zones = CF_ZONES.get(acct, [])
        if p == ['zones'] and self.command == 'GET':
            zs = [z for z in zones if ('name' not in q or z['name'] == q['name']) and ('status' not in q or z['status'] == q['status'])]
            return self.cf_page([{k: v for k, v in z.items() if k != 'records'} for z in zs], q)
        if len(p) < 2 or p[0] != 'zones':
            return self.cf_err(404, 7000, 'No route for that URI')
        zone = next((z for z in zones if z['id'] == p[1]), None)
        if zone is None:
            return self.cf_err(404, 7003, 'Could not route to /zones/%s, perhaps your object identifier is invalid?' % p[1])
        if p[2:] == ['purge_cache'] and self.command == 'POST':
            return self.cf_ok({'id': zone['id']})
        if p[2:3] != ['dns_records']:
            return self.cf_err(404, 7000, 'No route for that URI')
        recs = zone['records']
        if len(p) == 3:
            if self.command == 'GET':
                rs = [r for r in recs if ('name' not in q or r['name'] == q['name']) and ('type' not in q or r['type'] == q['type'])]
                return self.cf_page(rs, q)
            if self.command == 'POST':
                b = self.body()
                if not b or not b.get('type') or not b.get('name'):
                    return self.cf_err(400, 9000, 'DNS name is invalid.')
                content = b.get('content', '')
                if b['type'] == 'CAA' and b.get('data'):
                    d = b['data']
                    content = '%d %s "%s"' % (d.get('flags', 0), d.get('tag', ''), d.get('value', ''))
                r = cf_rec(zone, b['type'], b['name'], content, ttl=b.get('ttl', 1), proxied=b.get('proxied', False),
                           priority=b.get('priority'), data=b.get('data'))
                recs.append(r)
                return self.cf_ok(r)
            return self.cf_err(405, 10405, 'Method not allowed')
        rec = next((r for r in recs if r['id'] == p[3]), None)
        if rec is None:
            return self.cf_err(404, 81044, 'Record does not exist.')
        if self.command == 'GET':
            return self.cf_ok(rec)
        if self.command in ('PATCH', 'PUT'):
            b = self.body() or {}
            for k in ('type', 'name', 'content', 'ttl', 'proxied', 'priority', 'data', 'comment'):
                if k in b:
                    rec[k] = b[k]
            rec['proxied'] = bool(rec.get('proxied')) and rec['proxiable']
            return self.cf_ok(rec)
        if self.command == 'DELETE':
            recs.remove(rec)
            return self.cf_ok({'id': rec['id']})
        return self.cf_err(405, 10405, 'Method not allowed')

    # ---- DigitalOcean
    def do_err(self, status, ident, msg):
        return self.send(status, {'id': ident, 'message': msg, 'request_id': hexid()})

    def digitalocean(self, acct, p, q):
        if acct is None:
            return self.do_err(401, 'Unauthorized', 'Unable to authenticate you')
        doms = DO_DOMAINS.get(acct, [])
        per = max(1, min(int(q.get('per_page', 20)), 200))
        page = max(1, int(q.get('page', 1)))
        if p == ['domains'] and self.command == 'GET':
            chunk = doms[(page - 1) * per: page * per]
            return self.send(200, {'domains': [{k: v for k, v in d.items() if k != 'records'} for d in chunk],
                                   'links': {}, 'meta': {'total': len(doms)}})
        if len(p) < 3 or p[0] != 'domains' or p[2] != 'records':
            return self.do_err(404, 'not_found', 'The resource you were accessing could not be found.')
        dom = next((d for d in doms if d['name'] == p[1]), None)
        if dom is None:
            return self.do_err(404, 'not_found', 'The resource you were accessing could not be found.')
        recs = dom['records']

        def fq(r):
            return dom['name'] if r['name'] == '@' else r['name'] + '.' + dom['name']
        if len(p) == 3:
            if self.command == 'GET':
                rs = [r for r in recs if ('name' not in q or fq(r) == q['name']) and ('type' not in q or r['type'] == q['type'])]
                chunk = rs[(page - 1) * per: page * per]
                return self.send(200, {'domain_records': chunk, 'links': {}, 'meta': {'total': len(rs)}})
            if self.command == 'POST':
                b = self.body()
                if not b or b.get('type') not in ('A', 'AAAA', 'CAA', 'CNAME', 'MX', 'NS', 'SOA', 'SRV', 'TXT') or not b.get('name') or 'data' not in b:
                    return self.do_err(422, 'unprocessable_entity', 'Data needs to be a valid record')
                if b.get('ttl', 1800) < 30:
                    return self.do_err(422, 'unprocessable_entity', 'TTL must be at least 30 seconds')
                r = do_rec(b['type'], b['name'], b['data'], ttl=b.get('ttl', 1800), priority=b.get('priority'),
                           flags=b.get('flags'), tag=b.get('tag'))
                recs.append(r)
                return self.send(201, {'domain_record': r})
            return self.do_err(405, 'method_not_allowed', 'Method not allowed')
        rec = next((r for r in recs if str(r['id']) == p[3]), None)
        if rec is None:
            return self.do_err(404, 'not_found', 'The resource you were accessing could not be found.')
        if self.command == 'GET':
            return self.send(200, {'domain_record': rec})
        if self.command in ('PUT', 'PATCH'):
            b = self.body() or {}
            for k in ('type', 'name', 'data', 'priority', 'ttl', 'flags', 'tag'):
                if k in b:
                    rec[k] = b[k]
            return self.send(200, {'domain_record': rec})
        if self.command == 'DELETE':
            recs.remove(rec)
            return self.send(204)
        return self.do_err(405, 'method_not_allowed', 'Method not allowed')


import ssl
srv = ThreadingHTTPServer(('0.0.0.0', 443), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain('/root/fake/api.crt', '/root/fake/api.key')
srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
srv.serve_forever()
