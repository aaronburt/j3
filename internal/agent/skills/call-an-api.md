---
name: call-an-api
description: Use when the user wants data from a web API or code that talks to one.
---
# APIs
Read the current official docs for auth, limits and pagination. Try one small read-only call first. Handle errors and back off on 429. Keys come from saved secrets via `http_request` and `{{secret:NAME}}`, never written into shell or files. Ask before calls that change data or cost money.
