# Jammy for Android

The Android app is a branded build of
[universal-webview](https://github.com/aaronburt/universal-webview), a
config-driven WebView shell. Only Jammy's config and icons live here; the shell
itself stays generic.

- `app-config.json`: identity, colours and feature policies (schema in the
  shell's `docs/STAMP_OUT_GUIDE.md`).
- `res/`: Android resource overrides (launcher and Android 13+ themed icons).

## Building

`.github/workflows/android.yml` checks out the shell, drops these files in as
the `jammy` flavor, runs its unit tests and lint, and uploads a debug APK and a
release APK as workflow artifacts. Run it from the Actions tab, or it runs on
any change under `android/`.

Release APKs are signed when these repository secrets are set, and unsigned
otherwise: `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`,
`ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`.

To build locally (JDK 21 and an Android SDK with platform 36):

```sh
git clone https://github.com/aaronburt/universal-webview /tmp/uwv
mkdir -p /tmp/uwv/apps/jammy /tmp/uwv/app/src/jammy
cp android/app-config.json /tmp/uwv/apps/jammy/
cp -r android/res /tmp/uwv/app/src/jammy/
(cd /tmp/uwv && ./gradlew assembleJammyDebug)
```

## Emulator test

`.github/workflows/android-e2e.yml` starts the full Jammy stack on the runner,
runs the debug APK in an Android 15 emulator against it (`android/e2e/run.sh`),
logs in, and records screenshots and page layout metrics at several screen
sizes with the keyboard open and closed. Download them from the run's
`android-e2e` artifact. It needs no model key. Like the APK build, it runs only
when something under `android/` changes, or on demand from the Actions tab.

## Server setup

The app talks to `jammy-core` like a browser does, using the same session
cookie. If the phone reaches Jammy at an origin other than the one already in
`JAMMY_ALLOWED_ORIGINS`, add it there. Plain HTTP is accepted only for LAN,
`.local`, `.home.arpa` and Tailscale addresses; use HTTPS everywhere else.
