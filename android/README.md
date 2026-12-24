# Jammy for Android

A native Android app (Kotlin and Jetpack Compose) that talks to your Jammy
server through its [API](../docs/API.md).

| In the app | Opens in your browser |
| --- | --- |
| Chats with streaming replies, tool output, files and `/goal` | The terminal |
| Home: approvals, goals in progress, pinned apps and a box to ask for something | Pinning, unpinning and refresh schedules for apps |
| Goals, scheduled jobs and the activity feed | Adding passkeys |
| HTML files and pinned apps, in a sandbox | |
| Account and security: password, authenticator codes, API keys and signed-in devices | |
| Settings: models, media, approvals and `/goal` limits | |
| Memory, soul and skills | |
| Network, MCP, SSH, secrets, notifications and time zone | |

## Signing in

Enter the server's address, your username and password, and a code if you use
an authenticator. **Use an access key** is for a server that has no username
yet. The app keeps the session cookie, encrypted with a key in the Android
Keystore, and never the password. Signing the phone out from the web, or "Log
out everywhere", signs the app out too.

**Account and security**, at the top of Settings, changes your username and
password, turns authenticator codes on or off, creates, rotates and revokes API
keys, and signs devices out. Passkeys can be removed there; add them in the web
app.

**Fingerprint lock** (in Settings, behind the gear on Home; off by default,
Android 11 or later) asks for your
fingerprint or screen lock when you open the app or come back after 30 seconds.

Plain `http://` is accepted only for addresses on your own network or
Tailscale; use `https://` everywhere else. Under **Advanced** you can add
headers for an access proxy, or pick a client certificate (mTLS). Certificate
authorities you installed on the phone are trusted.

Replies keep running when you leave the app. To be told when one finishes or
needs approval, set an ntfy topic under Settings, Notifications.

Flavour, dark mode and how tool calls show are kept on the phone.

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
  an Android 15 emulator and walks through sign-in, the tabs, a new chat,
  settings pages and forms, creating a username and password, a pinned page that probes the sandbox, and a restart
  (`e2e/run.sh`). Before that, `e2e/update.sh` updates the app
  twice from releases served on the runner: once allowing installs, then
  expecting no prompt. Screenshots are in the run's `android-e2e` artifact.
- Each release attaches `jammy-vX.Y.apk`, signed with the permanent key, so it
  installs over the last one. Without that key it attaches `jammy-debug.apk`,
  which has to be uninstalled before each update.

## Updates

A released app checks GitHub for a new release when it is opened, offers it on
Home, and installs it (Settings, App updates). You allow Jammy to install apps
once. On Android 12 or later an app updating itself should then need no prompt;
where Android does ask, the app shows its prompt. Only releases that change `android/` are offered.
The download is checked against the release's `SHA256SUMS`, and Android refuses
one signed with a different key. Builds you make yourself do not check.

## Signing key

Create it once. On Windows, install [Git](https://git-scm.com/download/win) and
the [GitHub CLI](https://cli.github.com), sign in with `gh auth login`, and run
the script in Git Bash. On a phone, use [Termux](https://termux.dev)
(`pkg install openssl-tool gh`, then `termux-setup-storage`).

```sh
bash scripts/android-signing-key.sh
```

It writes the backup `jammy-signing-key.p12` (to Downloads on a phone, otherwise
your home directory), prints its password and stores the key in the repository's
`ANDROID_KEYSTORE_*` and `ANDROID_KEY_*` Actions secrets. Keep the file and the
password in a password manager. GitHub cannot show them again, and a different
key means uninstalling the app once more. To put a backed-up key back:

```sh
bash scripts/android-signing-key.sh --restore jammy-signing-key.p12
```

## Moving from the earlier app

Earlier releases were a WebView wrapper with the same application id. Android
installs this app over it only if both are signed with the same key; otherwise
uninstall the old one first. You sign in again either way.
