# Jammy for Android

A native Android app (Kotlin and Jetpack Compose) that talks to your Jammy
server through its [API](../docs/API.md).

| In the app | Opens in your browser |
| --- | --- |
| Chats with streaming replies, tool output, files and `/goal` | Models and settings |
| Home: approvals, goals in progress, pinned apps and a box to ask for something | Memory, soul and skills |
| Goals, scheduled jobs and the activity feed | Network, secrets, MCP, SSH and the terminal |
| HTML files and pinned apps, in a sandbox | Pinning, unpinning and refresh schedules for apps |

## Signing in

Enter the server's address and your access token. The app keeps the session
cookie, encrypted with a key in the Android Keystore, and never the token. "Log
out everywhere" on the web signs the app out too.

Plain `http://` is accepted only for addresses on your own network or
Tailscale; use `https://` everywhere else. Under **Advanced** you can add
headers for an access proxy, or pick a client certificate (mTLS). Certificate
authorities you installed on the phone are trusted.

Replies keep running when you leave the app. To be told when one finishes or
needs approval, set an ntfy topic in Settings on the web.

## HTML from the agent

HTML files and pinned apps open inside the app under the same policy the web UI
applies: scripts run, but the page has no origin, network or storage. The app
fetches the page itself, so the web view never holds your session. The page
cannot leave on its own; a tapped link asks before it opens in your browser. A
pinned app can save one JSON value of up to 64 KB, as on the web. HTML written
into a reply is shown as text, never rendered.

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
  an Android 15 emulator and walks through sign-in, the tabs, a new chat, a
  pinned page that probes the sandbox, and a restart (`e2e/run.sh`). Screenshots are in the run's `android-e2e` artifact.
- Each release attaches both APKs. The release APK is signed when the
  `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`
  and `ANDROID_KEY_PASSWORD` repository secrets are set.

## Moving from the earlier app

Earlier releases were a WebView wrapper with the same application id. Android
installs this app over it only if both are signed with the same key; otherwise
uninstall the old one first. You sign in again either way.
