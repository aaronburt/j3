# Jammy for Android

A native Android app (Kotlin and Jetpack Compose) that talks to your Jammy
server through its [API](../docs/API.md).

| In the app | Opens in your browser |
| --- | --- |
| Chats with streaming replies, tool output, files and `/goal` | Models and settings |
| Approvals, in a chat or from the inbox | The terminal |
| Scheduled jobs | Goals, activity and pinned apps |
| Settings: models, media, approvals, `/goal` limits | |
| Memory, soul and skills | |
| Network, MCP, SSH, secrets, notifications and time zone | |

## Signing in

Enter the server's address and your access token. The app keeps the session
cookie, encrypted with a key in the Android Keystore, and never the token. "Log
out everywhere" on the web signs the app out too.

Plain `http://` is accepted only for addresses on your own network or
Tailscale; use `https://` everywhere else. Under **Advanced** you can add
headers for an access proxy, or pick a client certificate (mTLS). Certificate
authorities you installed on the phone are trusted.

Replies keep running when you leave the app. To be told when one finishes or
needs approval, set an ntfy topic under Settings, Notifications.

Flavour, dark mode and how tool calls show are kept on the phone.

## Building

With JDK 21 and an Android SDK (platform 37.1), from this directory:

```sh
./gradlew testDebugUnitTest lintDebug assembleDebug
```

The APK is written to `app/build/outputs/apk/debug/`. Screenshots of the main
screens, drawn by the tests without an emulator, are in
`app/build/screenshots/`.

`LiveServerTest` drives the app against a running server with a working model
when `JAMMY_E2E_URL` and `JAMMY_E2E_TOKEN` are set; set the `shell_exec`
approval to "ask" first.

## CI

- `android.yml` tests, lints and builds on any change under `android/`.
- `android-e2e.yml` starts the Jammy stack, installs a minified release build in
  an Android 15 emulator and walks through sign-in, the tabs, a settings page, a new chat and a
  restart (`e2e/run.sh`). Screenshots are in the run's `android-e2e` artifact.
- Each release attaches both APKs. The release APK is signed when the
  `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`
  and `ANDROID_KEY_PASSWORD` repository secrets are set.

## Moving from the earlier app

Earlier releases were a WebView wrapper with the same application id. Android
installs this app over it only if both are signed with the same key; otherwise
uninstall the old one first. You sign in again either way.
