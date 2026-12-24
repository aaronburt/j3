---
name: watch-price-or-page
description: Use when the user wants to be told when a price, stock level or page changes.
---
# Watching for a change
1. Check it now and tell the user the current value, so they know it can be read.
2. Settle what counts as worth a message, such as below a price or back in stock.
3. Create the job with `schedule_create`. The run cannot see this chat, so the prompt must hold the exact URL, the value now, the condition, and: reply `NOTHING_TO_REPORT` unless the condition is met.
4. Daily is enough for most prices. Check more often only if the user needs it, and never so often that a site would mind.

If the page refuses automated visits, say it cannot be watched. A site that refuses you as a bot is closed to you: do not work round it with another tool, mirror, proxy or cookies. Use a different source and say which one refused.
