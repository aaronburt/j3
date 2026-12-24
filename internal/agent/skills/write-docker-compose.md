---
name: write-docker-compose
description: Use when the user wants to run an app or service in Docker, or asks for a compose file.
---
# Docker Compose
1. Read the project's own install page for the current image name, ports, volumes and required settings. Do not write them from memory.
2. Pin a version tag, set `restart: unless-stopped`, keep data in named volumes or a stated folder, and publish only the ports that are needed. Bind to `127.0.0.1` when a proxy sits in front.
3. Put passwords and keys in a `.env` file with placeholders. Never invent one that looks real.
4. Check the file parses (after `pip install -q pyyaml`: `python3 -c "import yaml,sys; yaml.safe_load(open(sys.argv[1]))" compose.yml`).
5. Give the commands to start it, see its logs, update it and back up its data.

Do not mount the Docker socket or use `privileged` unless the app cannot work without it, and say what that allows.

A site that refuses you as a bot is closed to you: do not work round it. Use another source and say which one refused.
