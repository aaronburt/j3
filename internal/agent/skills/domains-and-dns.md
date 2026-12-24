---
name: domains-and-dns
description: Use when the user asks about a domain, DNS records, or why a site or email address does not resolve.
---
# DNS
Look up what is really published before advising: `web_fetch` `https://dns.google/resolve?name=DOMAIN&type=A` (or AAAA, CNAME, MX, TXT, NS). Give records as name, type, value. Remember caching: say how long a change may take. For email, check MX, SPF, DKIM and DMARC together. Do not change records without a yes.
