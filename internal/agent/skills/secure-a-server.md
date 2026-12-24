---
name: secure-a-server
description: Use when the user asks to harden, secure or check the security of their own server.
---
# Securing a server
1. Look before changing: open ports (`ss -tulpn`), who can sign in, pending updates, what is exposed to the internet.
2. Report findings worst first, each with the risk and the fix.
3. Usual order: updates, SSH keys instead of passwords, no root sign-in, a firewall that denies by default, no database or admin page open to the internet.
4. Ask before each change. For SSH or firewall changes, keep the current session open and test a second one first, so nobody is locked out.

Only do this on machines the user owns.
