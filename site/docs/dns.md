---
title: DNS
description: Manage the DNS records of your zones at Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap or Gandi from the panel, point a website's names to this server, add the MX, SPF and DMARC records of your mail provider, and purge Cloudflare's cache.
---

# DNS

Nefo doesn't run a DNS server. It manages the records of your domains where their DNS is hosted, through the DNS provider's API: it adds, changes and deletes records, points a website's names at this server after a preview, adds the MX, SPF and DMARC records of your mail provider, validates certificates through DNS, and purges Cloudflare's cache.

You connect your DNS providers in **Settings** → **DNS providers**. Then:

- the **DNS** page, in the **Hosting** group of the left menu, lists the zones of every account and their records, adds, changes and deletes records, and purges Cloudflare's cache;
- **Point DNS here…** on a website's **Domains** tab points the website's names to this server in one step;
- **Set up email** on the DNS page adds the MX, SPF and DMARC records of a mail provider;
- wildcard certificates are validated through the same accounts: see [SSL certificates](./ssl#wildcard-certificates-through-cloudflare-dns).

Nefo only talks to the providers' APIs when you use one of these, and the credentials never appear in the panel's logs or messages.

## DNS providers

| Provider | Credentials | Shortest TTL | Proxy and cache |
|---|---|---|---|
| Cloudflare | **API token** | 1 minute | Yes |
| DigitalOcean | **API token** | 1 minute | No |
| Hetzner | **API token** | 1 minute | No |
| Vultr | **API key** | 2 minutes | No |
| Akamai (Linode) | **API token** | 5 minutes | No |
| Amazon Route 53 | **Access key ID** and **Secret access key** | 1 minute | No |
| Porkbun | **API key** and **Secret API key** | 10 minutes | No |
| Namecheap | **API user**, **API key** and **Client IP** | 1 minute | No |
| Gandi | **API token** | 5 minutes | No |

::: tip How the providers were tested
Cloudflare works as in earlier versions of Nefo. The other eight providers are new: they were built from each provider's published API documentation and tested against test servers that answer as that documentation says, not against real accounts. If a provider answers in a way Nefo doesn't expect, the message quotes the provider's own answer.
:::

### Add an account

1. Open **Settings**, then the **DNS providers** tab.
2. Click **Add a provider** and choose the provider. The dialog says where to create the credentials and which permissions they need, with a link to the provider's page.
3. Optional: enter a **Label (optional)**, such as `Shop`, to tell two accounts of the same provider apart.
4. Paste the credentials and click **Check and save**.

Nefo asks the provider whether the credentials work before it saves them. Secret values are never shown again: the list shows their last characters only, and the panel's own [API keys](./api) with read-only access see no credentials at all. To change an account, click the pencil: change its label, or tick **Replace the credentials**. **Check** lists the zones the account can see. Removing an account only makes Nefo forget it; nothing changes at the provider.

You can save up to 20 accounts, of the same provider or of different ones. Each domain uses the account whose zone holds it: for `shop.example.com`, a zone `shop.example.com` in one account wins over `example.com` in another. When two accounts hold the same zone, certificates validated through DNS and **Point DNS here…** use the account where the zone is active, and of those the one saved first (higher in the list). The DNS page then warns above the zone which account that is, and **Check** names such zones too. If the domain's name servers are those of the other account, delete the old copy of the zone at its provider, or remove that account here.

::: tip Updating from Nefo 0.26 or earlier
The Cloudflare API token you saved in **Settings** → **Cloudflare** becomes the first account in **DNS providers** when you update. There is nothing to do: the DNS page, **Point DNS here…** and the renewals of DNS-validated certificates keep working as before.
:::

### Cloudflare {#the-api-token}

One API token serves everything. It needs these permissions, for the zones (domains) you use on this server:

| Permission | What it is for |
|---|---|
| Zone → DNS → Edit | Listing, adding, changing and deleting records, **Point DNS here…**, and DNS validation of certificates. |
| Zone → Zone → Read | Listing the zones with their status and plan. Without it, the zone list can stay empty, or Cloudflare refuses to list the zones. |
| Zone → Cache Purge → Purge | **Purge cache** on the DNS page. |

1. In the Cloudflare dashboard, open **My Profile → API Tokens → Create Token**.
2. Start from the **Edit zone DNS** template. It gives Zone → DNS → Edit.
3. Click **+ Add more** and add Zone → Zone → Read and Zone → Cache Purge → Purge.
4. Under **Zone Resources**, include the zones you use here, or all zones of the account.
5. Create the token, copy it, and save it in Nefo: **Settings** → **DNS providers** → **Add a provider** → **Cloudflare** → **Check and save**.

When the token lacks a permission, Nefo names it, for example: "Cloudflare refused: the API token lacks the permission Zone → DNS → Edit for this zone." Edit the token in Cloudflare (**My Profile → API Tokens**, then **Edit** next to the token), add the permission for the zone, and save. Editing a token keeps its value, so there is nothing to change in Nefo. If you deleted or rolled the token, save the new one with **Replace the credentials**.

### DigitalOcean

In DigitalOcean, open **API → Tokens → Generate New Token**. Give it **Full Access**, or the custom scopes `domain:create`, `domain:read`, `domain:update` and `domain:delete`. The domains must be added in **Networking → Domains**.

### Hetzner

Hetzner's DNS moved to the Hetzner Console. Open the project that holds your DNS zones, go to **Security → API tokens**, and create a token with **Read & Write** permission. Tokens of the old DNS Console (`dns.hetzner.com`) no longer work. Only primary zones are listed.

### Vultr

In Vultr, open **Account → API**, enable the API and copy the key. If **Access Control** lists addresses, add this server's public IP address, or Vultr refuses with "Unauthorized IP address". The key of a sub-user needs the DNS permission.

### Akamai (Linode)

In Akamai Cloud Manager, open **Profile → API Tokens → Create a Personal Access Token**, and set **Domains** to **Read/Write**. Only primary (master) domains are listed: secondary domains are copies of another server's.

### Amazon Route 53

Create an IAM user with an access key, and allow it these actions:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["route53:ListHostedZones", "route53:ListResourceRecordSets"], "Resource": "*" },
    { "Effect": "Allow", "Action": "route53:ChangeResourceRecordSets", "Resource": "arn:aws:route53:::hostedzone/*" }
  ]
}
```

To limit the changes to some zones, replace `hostedzone/*` with their IDs. Private hosted zones are not listed. Alias records and records with a routing policy (weighted, latency, failover…) are listed but not changed: use the AWS console for them.

### Porkbun

Create an API key in Porkbun under **Account → API Access**. Then turn on **API ACCESS** for each domain (**Domain Management** → the domain → **Details**), or opt in all domains. A domain without API access is listed with "API access off", and its records can't be read. If the key is restricted, allow this server's IP address, the domains, and the read and DNS permissions.

### Namecheap

Namecheap's API has conditions:

- turn on API access under **Profile → Tools → Namecheap API Access**. Namecheap only allows it for accounts with at least 20 domains, a balance of at least 50 USD, or 50 USD spent in the last 2 years;
- whitelist this server's public IPv4 address there, and enter the same address as **Client IP**. IPv6 addresses are not accepted;
- the domains must use Namecheap's own DNS (BasicDNS or PremiumDNS).

Namecheap's API only reads and writes a domain's whole host list at once, so each change sends the whole list back. Make changes in Namecheap's dashboard or in Nefo, not in both at the same moment.

### Gandi

In Gandi, open **Organizations** → the organization that owns the domains → **Personal Access Tokens**, and create a token with the permission "Manage domain name technical configurations". The domains must use Gandi LiveDNS. Tokens expire after 7 days to 1 year: save a new one with **Replace the credentials** before then.

## The DNS page

The page shows one zone at a time. With several zones, choose one in the list at the top, grouped by account. Next to it stand the provider and account, the zone's status (**Active**, or a status such as **Pending** while the domain's name servers are not the provider's yet) and, at Cloudflare, its plan. When an account's zones can't be listed, for example because its token was deleted, the page says so above the zone and still shows the zones of the other accounts.

The table lists the zone's records: **Type**, **Name** (`@` is the zone itself, `www` is `www.example.com`), **Content**, **Proxy** (Cloudflare zones only) and **TTL**. Filter it by type, or search names and content. A zone with more than 5,000 records shows its first 5,000; use the provider's dashboard for the others.

Nefo can add and change A, AAAA, CNAME, TXT, MX and CAA records. Other types, such as NS or SRV, are listed with "in Cloudflare" (or the name of the zone's provider): change them in the provider's dashboard.

### Add or change a record

Click **Add record**, or **Edit** on a record's row. A record's type can't change: delete it and add a new one. Nefo checks the record before it sends it to the provider:

| Type | What to enter |
|---|---|
| A | An IPv4 address, such as `203.0.113.10`. |
| AAAA | An IPv6 address, such as `2001:db8::10`. |
| CNAME | The host name this name is an alias of, such as `example.com`. It can't point to its own name. |
| TXT | One line of text, up to 2,048 characters: plain text, which is split into strings of 255 characters, or `"quoted strings"` of up to 255 characters each. Quote the whole value or none of it. |
| MX | The mail server's host name, such as `mail.example.com`, and a **Priority** from 0 to 65535 (lower is tried first). |
| CAA | A **Tag**: `issue` or `issuewild` with a CA's domain, such as `letsencrypt.org` (`;` allows no CA), or `iodef` with a `mailto:` or `https://` address. **Flags** are 0, or 128 for critical. |

**TTL** is **Auto** or a fixed time from the provider's shortest TTL (see [DNS providers](#dns-providers)) to 1 day. **Auto** is Cloudflare's, Hetzner's, Akamai's or Porkbun's own default; at the other providers it is a fixed TTL shown next to it, such as "Auto (30 min)".

Some providers keep the records of a name and type as one set (Route 53, Hetzner, Gandi). Nefo still shows each value as its own row, and changing one value leaves the others of the set as they are.

### Proxied or DNS only

At Cloudflare, A, AAAA and CNAME records can be **Proxied** (Cloudflare's orange cloud): visitors then reach Cloudflare, which passes web requests on to the address and hides it. Proxied records always have the automatic TTL. **DNS only** (grey cloud) answers with the address itself. Other record types are always DNS only. The other providers have no proxy, so their records are always DNS only, and the **Proxy** column and switch are not shown for their zones.

Cloudflare's proxy only passes HTTP and HTTPS on ports 80 and 443 (and a few others). Keep everything else DNS only: SSH, mail, and the panel.

::: warning Keep the panel's name DNS only
If you open the panel through a name such as `panel.example.com`, keep that record **DNS only**. Cloudflare's proxy doesn't pass the panel's port, so with the orange cloud the panel no longer opens through that name. The DNS page and **Point DNS here…** warn you when the record is proxied.
:::

## Point a website to this server

1. Open **Websites**, then the website's **Domains** tab.
2. Under **DNS at your DNS provider**, click **Point DNS here…**.
3. Check the addresses and the choices:
   - **This server's public IPv4 address**, read from the server's network interfaces;
   - **Also publish an IPv6 address (AAAA)**, ticked when the server has a public IPv6 address;
   - **Proxied through Cloudflare (orange cloud)**, shown when a name is in a Cloudflare zone.
4. Read the preview: for each name and type, the record **Now** and **After**, marked **new**, **changed**, **removed** or **no change**. When the names are in zones of several accounts, each name shows its account.
5. Click **Apply**.

Nefo only changes the records of the website's names, its domain and extra domain names; records of other names are never touched. Each name's records change at the account whose zone holds it. For each name:

- one A record points to this server: an existing A record is updated, or a new one is created, and other A records of the name are removed;
- with IPv6, the same happens to its AAAA records. Without it, AAAA records that point to another server are removed, since IPv6 visitors and Let's Encrypt would reach that server instead;
- a CNAME record is replaced by the A record, unless it points to another name of the website (`www` → `example.com` stays as it is);
- names that are in no zone of your accounts are left alone, and the preview lists them.

When you click **Apply**, Nefo works the changes out again. If the records changed at the provider since the preview, nothing is changed and Nefo shows the new preview: "The records at the DNS provider changed since the preview."

If the server is behind NAT and has only a private IPv4 address, Nefo says "No public IPv4 address was found on this server's network interfaces". Type the public address that reaches the server. Nefo asks no outside service for it.

### Let's Encrypt behind the orange cloud

Let's Encrypt checks a website over plain HTTP. With the proxy on, Cloudflare's **Always Use HTTPS** setting (**SSL/TLS → Edge Certificates**) answers that check with a redirect before it reaches the server, and the certificate fails. Either:

- turn **Always Use HTTPS** off in Cloudflare, and turn on [Redirect HTTP to HTTPS](./ssl#redirect-http-to-https) in Nefo instead; or
- tick **Validate through DNS** on the website's **SSL / HTTPS** tab, and leave Cloudflare's settings as they are.

Once the website has a certificate, set Cloudflare's **SSL/TLS** encryption mode to **Full (strict)**. With **Flexible**, Cloudflare reaches the server over HTTP, and **Redirect HTTP to HTTPS** sends it back to HTTPS in a loop.

## How do I set up the DNS records for my e-mail? {#set-up-email-records}

Nefo doesn't host mailboxes (see [Mail and alerts](./mail-alerts)). If your mail is hosted by Google Workspace, Microsoft 365, Zoho Mail or another provider, or forwarded by Cloudflare Email Routing, Nefo can add the DNS records the provider needs, at any of the DNS providers above:

| Record | What it does |
|---|---|
| MX | Says which servers receive mail for the domain. |
| SPF (a TXT record) | Says which servers may send mail for the domain. |
| DMARC (a TXT record at `_dmarc`) | Tells receiving servers what to do with mail that fails SPF and DKIM checks, and where to send reports. |
| DKIM (a TXT or CNAME record) | Publishes the key your provider signs mail with. |

Nothing changes until you have seen the list of changes and applied it.

1. Open **DNS** and choose the zone.
2. Click **Set up email**.
3. Under **Mail provider**, choose **Google Workspace**, **Microsoft 365**, **Zoho Mail**, **Cloudflare Email Routing** or **Other provider**. **Cloudflare Email Routing** is only offered for zones at Cloudflare.
4. Optional: in **Mail domain**, enter a name in the zone, such as `mail` for `mail.example.com`. Leave it empty for the zone itself.
5. Optional: enter a **DMARC report address (optional)**, and paste the DKIM record if you have it already (see below).
6. Click **Show the changes**. The table lists each record with its **Now** and **After** value and what happens to it: new, changed, removed, no change, or other provider.
7. Click the apply button, such as **Apply 4 changes**.

If you change a field after the preview, click **Preview again** before you apply. If the records at the provider changed in the meantime, Nefo refuses and shows the new preview.

### What each provider gets

| Provider | MX records | SPF include |
|---|---|---|
| **Google Workspace** | `smtp.google.com`, priority 1 | `include:_spf.google.com` |
| **Microsoft 365** | `example-com.mail.protection.outlook.com` (your domain with dashes for dots), priority 0 | `include:spf.protection.outlook.com` |
| **Zoho Mail** | `mx.zoho.com` (10), `mx2.zoho.com` (20), `mx3.zoho.com` (50), with the domain of the chosen **Zoho data centre**: zoho.com, zoho.eu, zoho.in or zoho.com.au | `include:zohomail.com`, or `zohomail.eu`, `zohomail.in`, `zohomail.com.au` |
| **Cloudflare Email Routing** | `route1.mx.cloudflare.net`, `route2.mx.cloudflare.net`, `route3.mx.cloudflare.net` | `include:_spf.mx.cloudflare.net` |
| **Other provider** | The servers you enter under **Mail servers (MX)**, up to 5, each with a priority | The domain in **SPF include (optional)** and the addresses in **Sending addresses (optional)**; with neither, `mx` |

Some details:

- **Google Workspace**: if the zone already has Google's older MX records (`aspmx.l.google.com` and the others), Nefo keeps them and adds nothing.
- **Microsoft 365**: Microsoft gives each domain its own MX host. Compare the value in the preview with the one the Microsoft 365 admin center shows for the domain. If it is different, choose **Other provider** and enter it. An MX record that already points to Microsoft 365 is kept as it is.
- **Zoho Mail**: choose the data centre whose address you sign in at. For another Zoho data centre, choose **Other provider** and enter the values Zoho shows.
- **Cloudflare Email Routing**: mail arrives only after you turn on Email Routing for the zone in the Cloudflare dashboard and add a destination address there. Existing Cloudflare routing records keep the priorities Cloudflare gave them.

### SPF: always one record

A domain must have exactly one SPF record; two make the SPF check fail. Nefo never adds a second one:

- If the zone has an SPF record, Nefo keeps everything in it, adds the provider's include, and keeps its ending (`-all`, `~all` or `?all`). A record without an ending gets `~all`.
- If the zone has several SPF records, Nefo merges them into one: it changes the first and removes the others.
- If you set up an SMTP relay in **Settings** → **E-mail**, the SPF record also allows the relay's provider (for example `include:sendgrid.net` for SendGrid, `include:mailgun.org` for Mailgun, `include:amazonses.com` for Amazon SES), so mail your websites send passes the check. The preview says so.
- An SPF record that needs more than 10 DNS lookups (`include`, `a`, `mx`, `ptr`, `exists`, `redirect`) fails at many receivers. The preview warns you; remove the includes you no longer use.

### MX records of another provider

MX records that point to another provider are marked "other provider". Mail would go to both providers, so they have to go: tick **Replace the existing MX records** to remove them. Nefo refuses to apply the changes until you do, or until you remove those records yourself.

::: warning
Mail stops reaching the old provider as soon as its MX records are removed. Move your mailboxes first.
:::

### DMARC

Nefo adds `v=DMARC1; p=none` at `_dmarc`, with `rua=mailto:` and your address when you enter a **DMARC report address (optional)**. With `p=none`, no mail is rejected: receiving servers only send reports. When the reports show that all your mail passes, you can make the policy stricter (`p=quarantine`, then `p=reject`) by editing the record on the DNS page.

If the zone already has a DMARC record, Nefo leaves it as it is.

### DKIM

The mail provider makes the DKIM key, so Nefo can't create it. Under **DKIM signature**, the dialog says where to find it at your provider:

- **Google Workspace**: in the Google Admin console, open Apps → Google Workspace → Gmail → Authenticate email, and generate a new record. Its name is `google._domainkey` and its type TXT.
- **Microsoft 365**: in the Microsoft Defender portal, open the DKIM settings of the domain. Microsoft gives two CNAME records, `selector1._domainkey` and `selector2._domainkey`; the dialog has a row for each.
- **Zoho Mail**: in the Zoho Mail Admin Console, open the domain's DKIM settings and add a selector. Enter the selector's name followed by `._domainkey` and the TXT value.
- **Cloudflare Email Routing** needs no DKIM record here: Cloudflare adds what it needs when you turn Email Routing on.
- **Other provider**: ask the provider for its DKIM record.

Paste the **Record name** and **Value**, choose the **Type** (TXT or CNAME), and preview. A name such as `google._domainkey` is under the mail domain; a full name is also accepted. A DKIM record with the same name is replaced. Leave the value empty to add the DKIM record later: run **Set up email** again, with the same provider, when you have it. Then finish the setup at the provider (Google: **Start authentication**; Microsoft and Zoho: turn DKIM on or verify it).

Running **Set up email** again is safe: records that are already right are shown as "no change".

Every record Nefo adds, changes or removes is written to the activity log, like other DNS changes.

## Purge Cloudflare's cache

With the proxy on, Cloudflare keeps copies of your files. After you change them, click **Purge cache** on the DNS page (Cloudflare zones only):

- **Everything** empties Cloudflare's cache for the whole zone. Cloudflare then fetches every file from the server again, so the websites can be slower for a few minutes;
- **These URLs** purges up to 30 addresses of the zone at a time, one per line, such as `https://example.com/style.css`.

This is Cloudflare's cache, not the website's own [page cache](./websites#page-cache) on this server.

## Activity log

Every change is recorded in the activity log (**Account** → **Recent activity**): "Added a DNS record", "Changed a DNS record", "Deleted a DNS record" and "Purged Cloudflare's cache", with the record's type, name and content. **Point DNS here…** records each record it changes. Adding, changing and removing an account in **DNS providers** is recorded too ("Added a DNS provider account"), with the provider and the label, never the credentials.

## What it costs

Nothing runs in the background for DNS: no daemon, no memory used while you don't use it. The panel sends requests to a provider only when you open the DNS page, preview or apply changes, check an account, or get a certificate through DNS. The credentials are kept in the panel's database, which only root can read.

## Messages

| Message | What to do |
|---|---|
| `No DNS provider is connected.` | Add an account in **Settings** → **DNS providers**. |
| `Cloudflare refused: the API token lacks the permission …` | Add the permission it names to the token: see [Cloudflare](#the-api-token). |
| `Cloudflare did not accept this token.` | The token is wrong, expired or deleted. Create a new one. |
| `The DNS provider did not accept the credentials (…)` | The credentials are wrong, expired or deleted. Create new ones and use **Replace the credentials**. |
| `The DNS provider refused (…): the credentials lack a permission.` | Give the credentials the permissions in the provider's section above, and the domain if they are limited to some domains, or create new ones. |
| `The DNS provider refuses requests from this server's IP address (…)` | Allow this server's public IP address for the API at the provider: in Vultr's **Access Control**, in the Porkbun key's restrictions, or in Namecheap's whitelist. |
| `Namecheap did not accept the API user and key (…)` | Check them, and that API access is on: see [Namecheap](#namecheap). |
| `None of these names is in a zone of your DNS provider accounts` | Add the account that hosts the domain, or (at Cloudflare) the zone to the token's **Zone Resources**, or set the records where the domain's DNS is hosted. |
| `Cloudflare does not answer for example.com yet (pending).` | Change the domain's name servers at your registrar to the two the provider shows. |
| `Porkbun's API access is off …` | Turn on **API ACCESS** for the domain in Porkbun, or opt in all domains. |
| `example.com is also in …` | The zone is in two accounts: see [Add an account](#add-an-account). |
| `This DNS provider accepts a TTL of at least … seconds.` | Choose a longer TTL, or **Auto**. |
| `Cloudflare refused: …` or `The DNS provider answered with an error: …` | The provider's own message, for example when a CNAME and an A record would share a name. |
