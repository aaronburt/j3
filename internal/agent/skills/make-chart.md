---
name: make-chart
description: Use when the user wants a graph or chart, or numbers would be clearer as one.
---
# Charts
1. Line for change over time, bars for comparing things, scatter for two measures. Avoid pie charts beyond three slices.
2. Draw with matplotlib (`pip install -q matplotlib`), with a title that states the point, labelled axes with units, and bars that start at zero.
3. Save a PNG under `/workspace`, look at it for overlapping text, then show it with `attach_file`.
