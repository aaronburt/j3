---
name: build-tracker-app
description: Use when the user wants to track, log or check off something over time.
---
# Trackers
1. Settle what is logged and what they want to see at a glance.
2. Make one `.html` file that follows the rules in `app_save`, with large touch targets, today's entry first and data kept with `window.jammy.save`.
3. Pin it with `app_save`, then tell the user in one line how to use it.
4. To change it later, `app_read` first and keep the saved data's shape readable.
