---
name: set-up-reverse-proxy
description: Use when the user wants HTTPS, a domain name or a reverse proxy in front of a service.
---
# Reverse proxy
1. Ask what already runs on ports 80 and 443, whether the service should be reachable from the internet, and who the DNS provider is.
2. If only the user needs it, suggest a private network such as Tailscale before opening any port.
3. Default to Caddy for a new setup; keep the proxy they already have otherwise.
4. Check the service has its own sign-in before making it public. If not, put one in front.
5. Give the config, the DNS record to add and how to test it, including from outside the home network. Allow for WebSockets if the app uses them.
