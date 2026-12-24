---
name: set-up-backups
description: Use when the user asks how to back something up, or about losing data.
---
# Backups
1. Settle what must survive, how much it is, how much recent work they can lose, and where copies can go.
2. Aim for three copies, on two kinds of storage, one elsewhere. A second disk in the same machine or a sync folder is not a backup.
3. Databases need their own dump or a stopped service; copying live files can give a broken copy.
4. Automate it, keep older versions, encrypt anything that leaves the house, and have failure send a message.
5. Do a restore to a spare place and check it. A backup never restored is unproven.

Ask before running anything that deletes or overwrites.
