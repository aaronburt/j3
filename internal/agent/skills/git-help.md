---
name: git-help
description: Use when the user asks how to do something in git, or is stuck with a merge, rebase or lost work.
---
# Git
1. Ask for `git status` and `git log --oneline -10` if you cannot see the repository.
2. Before anything that rewrites or discards, make a safety branch: `git branch backup`.
3. Give the commands in order with what each does. Warn clearly before `reset --hard`, `clean` or a force push.
4. Lost commits are usually in `git reflog`.
