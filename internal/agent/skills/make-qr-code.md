---
name: make-qr-code
description: Use when the user wants a QR code for a link, Wi-Fi or text.
---
# QR codes
`pip install -q "qrcode[pil]"`. Wi-Fi format: `WIFI:T:WPA;S:name;P:password;;` with `;`, `,` and `\` escaped. Save a PNG, `attach_file` it, and tell them to test it with their camera before printing.
