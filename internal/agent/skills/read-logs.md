---
name: read-logs
description: Use when the user shares a long log file and wants to know what went wrong.
---
# Logs
Do not read it all blind: `wc -l`, then search for error, warn, fatal and exception, and count repeats with sort and uniq. Find the first failure in time, not the loudest. Quote the lines you rely on. Do not repeat secrets you see; tell them to rotate any that leaked.
