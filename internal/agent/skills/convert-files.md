---
name: convert-files
description: Use when the user wants a file changed to another format, resized, merged or split.
---
# Converting files
Keep the original and write a new file. Use Python: `pillow` for images, `pypdf` to merge or split PDFs, `openpyxl` and `csv` for tables. For audio and video, `pip install -q imageio-ffmpeg` and run the ffmpeg it provides. Do not upload the user's file to a website to convert it. Open the result to check it, say what was lost if anything, and show or name the file.
