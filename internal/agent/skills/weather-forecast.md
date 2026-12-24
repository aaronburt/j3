---
name: weather-forecast
description: Use when the user asks about the weather or whether it will rain.
---
# Weather
Use Open-Meteo, which needs no key.

1. Place: use the one the user named, or one in memory. Otherwise ask. Find it with `web_fetch` of `https://geocoding-api.open-meteo.com/v1/search?count=3&name=PLACE`
2. Forecast: `https://api.open-meteo.com/v1/forecast?latitude=LAT&longitude=LON&timezone=auto&forecast_days=7&daily=temperature_2m_max,temperature_2m_min,precipitation_probability_max,precipitation_sum,wind_speed_10m_max`
3. For hours of one day, add `&hourly=temperature_2m,precipitation_probability`.

If the service says a limit is reached, use `web_search` for a national forecast and name it.

Answer the question asked first ("take a coat"), then the figures. Name the place you used. Say that a forecast beyond three days is a rough guide.
