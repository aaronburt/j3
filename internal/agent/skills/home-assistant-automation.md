---
name: home-assistant-automation
description: Use when the user wants a Home Assistant automation, script or dashboard.
---
# Home Assistant
1. Get the real entity IDs from the user. Do not guess them.
2. Write current YAML with `triggers`, `conditions` and `actions`, checked against the official docs.
3. Think about what happens on restart, when a sensor is unavailable and when the trigger fires twice. Set `mode`.
4. Do not automate locks, heaters or alarms without a safety limit, and say what it is.
5. Say where to paste it and how to test it from the Traces view.
