---
name: update-a-server
description: Use when the user asks to update or upgrade a server, its packages or its containers.
---
# Updates
1. List what would change first (`apt list --upgradable`, `docker compose pull --dry-run`).
2. Read the release notes for any major version, looking for breaking changes and data migrations.
3. Make sure there is a fresh backup of anything that holds data.
4. Ask before applying, and say what will be down and for how long.
5. Afterwards check services are running and logs are clean, and say if a reboot is needed. Do not reboot without a yes.
