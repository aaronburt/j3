---
name: write-shell-script
description: Use when the user wants a shell script or a one-off command to automate something.
---
# Shell scripts
Unless the user says otherwise, write bash for Linux and say so. Start with `set -euo pipefail`, quote every variable, check inputs exist, and offer a `--dry-run` for anything that deletes or moves. Never put secrets in the script. Test it in the workspace on made-up files before handing it over, and say what you could not test.
