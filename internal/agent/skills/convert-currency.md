---
name: convert-currency
description: Use when the user asks to convert money or what an exchange rate is.
---
# Currency
`web_fetch` `https://api.frankfurter.app/latest?from=GBP&to=EUR,USD` with the codes you need. For a past day, use `https://api.frankfurter.app/2026-01-15?from=GBP&to=EUR`.

Calculate with Python. Give the rate's date, and say it is a reference rate: banks and cards add their own fees. If a currency is missing, search for it and name the source. Never use a rate from memory.
