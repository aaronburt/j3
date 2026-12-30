# Jammy API

The web UI and the Android app are both clients of this API. It is served by
`jammy-core` on the same address as the UI. Bodies are JSON unless noted, and
errors are `{"error": "..."}`.

## Signing in

| Request | Effect |
| --- | --- |
| `GET /api/auth/methods` | `{account, passkey}`: whether a username and password exist, and any passkeys. No sign-in needed. |
| `POST /api/auth/login` `{"username", "password", "code?"}` | Sets the `jammy_session` cookie (30 days). `401` with `code_required: true` means send again with an authenticator or recovery code. |
| `POST /api/auth/login` `{"token": "<JAMMY_ACCESS_TOKEN>"}` | The same, only while no account exists; `403` afterwards. |
| `POST /api/auth/passkey/options`, `POST /api/auth/passkey/login` | WebAuthn sign-in: `options` returns `{id, publicKey}`; send `{id, credential}` back. |
| `POST /api/auth/refresh` | Reissues a valid cookie for another 30 days. Cookie only. |
| `GET /api/auth/me` | 204 when signed in, 401 otherwise. |
| `POST /api/auth/logout` | Ends this session. |
| `POST /api/auth/logout-all` | Ends every session. API keys keep working. |

Every other request, including `/ws`, needs the cookie or
`Authorization: Bearer <API key>`. Until an account exists, the access token is
the API key. An app should sign in once, keep the cookie and refresh it on
start, so that it never stores a password and the owner can sign it out. Ten
failed attempts from one address within five minutes return 429 with
`Retry-After`. Send a `User-Agent`: it names the device in the owner's list.

A browser request that changes something (anything but `GET`, `HEAD` or
`OPTIONS`) must come from Jammy's own origin or one in `JAMMY_ALLOWED_ORIGINS`,
or it gets `403`; a sibling subdomain is another origin. Requests with a bearer
key, and clients that send neither `Sec-Fetch-Site` nor `Origin`, are not
affected.

## API keys

A key has one of three scopes. A request outside it gets `403`.

| Scope | May |
| --- | --- |
| `read` | `GET` anything. No `/ws`. |
| `chat` | Also create and rename chats, upload files, and use `/ws` to send and stop messages. No approvals, settings or terminal. |
| `full` | Everything below except `/api/account`. |

## Account

Session cookie only; API keys get `403`. `current` is the current password
(the access token when creating the account). A wrong one is `403`.

| Request | Effect |
| --- | --- |
| `GET /api/account` | `{account, username, totp, recovery_codes_left, passkeys[], keys[], devices[]}`. Times are Unix seconds. |
| `PUT /api/account` `{username, password, current}` | Creates the account, or changes it and signs out other devices. Password: 12 characters or more. |
| `POST /api/account/totp` `{current}` | `{secret, uri}` to add to an authenticator. |
| `PUT /api/account/totp` `{code}` | Turns codes on. Returns `{recovery_codes}`, once. |
| `DELETE /api/account/totp` `{current}` | Turns codes off. |
| `POST /api/account/recovery-codes` `{current}` | Replaces the recovery codes. |
| `POST /api/account/passkeys/options` `{current}`, `POST /api/account/passkeys` `{id, name, credential}` | Adds a passkey. |
| `DELETE /api/account/passkeys/{id}` `{current}` | Removes one. |
| `POST /api/account/keys` `{name, scope, expires_days, current}` | New key; `key` is returned once. `expires_days` 0 is never. |
| `POST /api/account/keys/{id}/rotate` `{current}` | New secret for the key; the old one stops at once. |
| `DELETE /api/account/keys/{id}` | Revokes it. |
| `DELETE /api/account/devices/{id}` | Signs that device out. |

## Chats

| Request | Returns |
| --- | --- |
| `GET /api/sessions` | `[{id, title, provider, model, parent_id?, goal?, tokens_in, tokens_out, cost_usd, updated_at}]` |
| `POST /api/sessions` | A new chat. Optional `{title, provider, model}`. |
| `PATCH /api/sessions/{id}` | Change `title`, `provider` or `model`. |
| `DELETE /api/sessions/{id}` | Deletes the chat and stops its turn. |
| `GET /api/sessions/{id}/messages` | `[{id, role, text, payload, tool_call_id?, tokens_in, tokens_out, cost_usd, created_at}]` |
| `DELETE /api/sessions/{id}/messages/{mid}` | Deletes a message. |
| `GET /api/search?q=` | `[{message_id, session_id, snippet}]` |

`role` is `user`, `assistant` or `tool`. An assistant message's
`payload.tool_calls[]` holds `{id, function: {name, arguments}}`; the matching
`tool` message has that id in `tool_call_id`. A user message may carry
`payload.attachments[]` of `{name, path, content_type}`.

### Cards

Jammy can answer with one of three fixed cards, which the client draws itself.
All text in a card was written by the model: show it as plain text. The `tool`
message of the call that made one has `card`, as does its `tool_output` event:

```json
{"id": "call_1", "kind": "question", "title": "Which days suit you?", "detail": "",
 "options": [{"label": "Weekdays"}, {"label": "Weekends", "detail": "Sat and Sun"}],
 "state": "open", "can_change": false}
```

| Field | Meaning |
| --- | --- |
| `kind` | `question`, `form` or `summary`. Draw the card in place of the tool call. |
| `options[]` | Question: `{label, detail?}`. |
| `fields[]` | Form: `{label, type, value, min, max, step, unit?, choices?}`. `type` is `date`, `number`, `slider` or `pick`; `value` is Jammy's guess, as a string. |
| `warning`, `sections[]` | Summary: something to check first, and `{heading, text}` shown on request. |
| `state` | `open`, `answered`, `chat` (answered by a typed message) or `closed` (a newer card replaced it). A summary has none. |
| `answer`, `can_change` | What was answered, and whether it may still be changed. |

Answer with `card_answer`: `answer` is `{card, option}` (counted from 1),
`{card, text}` for the user's own words, or `{card, values}` with one string per
field in order. Send `change: true` to replace an earlier answer. A refused
answer gets an `error` event. The accepted one is stored as a user message with
`card_answer`, echoed by `user_message` with `card_answer`: when the card is in
the chat, show the answer on it and not as a bubble.

## Files

`POST /api/uploads` takes `multipart/form-data` with a `file` field (10 MB at
most) and returns `{name, path, size, content_type}`. Send that object in
`prompt_send`'s `attachments`. `GET /api/uploads/{name}` reads one back, where
`name` is the last part of `path`.

## Live turns: `GET /ws`

A WebSocket carrying JSON text messages. A browser's `Origin` must match the
server; a native client sends none. A turn belongs to the server, not the
socket: closing the socket leaves it running, for up to 24 hours. After
(re)connecting, load a chat's messages and then send `session_watch` to rejoin
whatever is still running there.

Client to server:

| `type` | Fields |
| --- | --- |
| `prompt_send` | `session_id`, `prompt`, `goal?`, `attachments?`. Sent while a turn runs, it steers that turn. |
| `turn_cancel` | `session_id` |
| `session_watch` | `session_id`. Replays the running turn's partial text and pending approvals; sends nothing when idle. |
| `approval_reply` | `tool_call_id`, `approve`, `always?` |
| `card_answer` | `session_id`, `answer`, `change?`. See Cards. A `chat` key may send it. |
| `pty_attach`, `pty_input`, `pty_resize`, `pty_detach` | `id`, plus `data` or `cols` and `rows` |

Server to client. Events for all chats arrive on every socket, so filter by
`session_id`. Ignore types you do not know.

| `type` | Meaning and fields |
| --- | --- |
| `turn_started`, `turn_done` | `turn_done` has `text: "cancelled"` after a stop. |
| `user_message` | A prompt was accepted (`text`, and `card_answer` if it answered a card). |
| `token_delta` | The next piece of the reply (`text`). |
| `tool_start`, `tool_output`, `tool_end` | `tool_call_id`, `name`, `arguments`, `text`; `tool_output` may carry `card`. |
| `approval_required` | `tool_call_id`, `name`, `text` (preview), `reason?`, `can_always?` (the call runs a script that can be always allowed). |
| `approval_resolved` | `tool_call_id`, `text` is `approved` or `denied`. |
| `approvals_changed` | Reload `GET /api/approvals`. |
| `notices_changed` | Reload `GET /api/notices`. |
| `cost_update` | `tokens_in`, `tokens_out`, `cost_usd`. |
| `steer_applied`, `goal_extended` | The turn took a new message, or got more steps. |
| `session_updated` | Reload the chat list. |
| `cron_completed`, `goal_checkin`, `apps_changed`, `egress_blocked` | A job or goal check-in finished, the pinned apps changed, a request was blocked. |
| `error` | `text`. |

## Approvals inbox

Approvals that no open connection owns: scheduled runs, and chats whose socket
has closed. `GET /api/approvals` returns
`[{id, session_id, title, tool, preview, reason?, can_always?, created_at}]`;
`POST /api/approvals/{id}` takes `{"approve": true|false, "always"?: true}`.

`GET /api/allowed-scripts` returns `[{"hash","label","added_at"}]`, the scripts
allowed with `always`; `DELETE /api/allowed-scripts/{hash}` revokes one.

## Notices

What the bell in the web UI lists, newest first. Approvals are not among them.

- `GET /api/notices` returns `[{ "id", "kind", "title", "question"?, "session_id", "created_at" }]`.
  `kind` is `report`, `job_failed`, `question`, `goal_report`, `goal_failed`,
  `reply`, `reply_failed`, `sign_in` or `blocked`. Show the title of a kind you
  do not know. `session_id` is empty when there is no chat to open.
- `DELETE /api/notices/{id}` dismisses one.
- `DELETE /api/notices?up_to={id}` dismisses that one and every older one, so a
  notice that arrived since you loaded the list stays.

## Scheduled jobs

`GET /api/crons` returns
`[{id, name, schedule, prompt, provider, model, max_steps, enabled, last_run_at, last_status, last_session_id, once}]`.
`POST /api/crons`, `PUT /api/crons/{id}` (the whole job), `DELETE /api/crons/{id}`
and `POST /api/crons/{id}/run` manage them.

## Time zone

A schedule saved without a `CRON_TZ=` prefix is stored with the user's zone in
front. A client should report its device's zone after signing in and when it
returns to the foreground: `PUT /api/timezone` `{"detected": "Europe/London"}`.
`{"choice": "<zone>"}` overrides it (`""` returns to automatic).
`GET /api/timezone` returns `{zone, choice, detected}`.

## Goals, apps and activity

`/api/goals`, `/api/apps` and `GET /api/activity` back those three screens.
A goal's `card`, when present, asks its `question`; answer it with `card_answer`
to the goal's `session_id`.
A goal's `objective` is the short text its card shows. `instructions` is how its
check-ins should work: clients offer it when editing and leave it off the card.
Each step of its `plan` has `text` and `done`, and when Jammy gave them, `proof`
(what shows that a ticked step is finished) or `waiting_on` (`user`, `date` or
`other`) with `blocked` (why an open step could not be finished at the last look).
`deadline` is a date (`YYYY-MM-DD`), `none` when the user wants no end date, or empty
while nobody has said; it can be written, which clears `deadline_why`, a few words
on where the date came from. `answer`, `answer_detail` and `answered_at` are Jammy's
best answer so far and when it changed; they are empty until there is one.
Creating a goal, or changing what it is for or its deadline, starts a check-in at once.
`resume_at` is when Jammy may carry on with a goal's open steps before
`next_check_at`, or null when it will not. `notes` is its progress log, oldest
first: `steps` are the plan steps an entry finished, `checkin_at` is the same for
every entry of one check-in (null outside one), and the entry that ends a
check-in has a `summary` of what was done and understood. `heartbeat_minutes` in
`/api/settings` sets how often that is looked at; 0 is off. `goal_reasoning` there is the
reasoning level in goals' chats: `highest` (the most the model offers, the
default), `auto` (follow `reasoning_effort`), `low`, `medium` or `high`.

A session with `goal: true` is a goal's own chat, including one whose goal was
deleted. Leave it out of the list of chats; search still finds its messages.

An app with `card: true` is simple enough to use on its card. Its saved data has
a revision, `state_rev`, which the page served to a browser carries as
`jammyRev` in each save message. `PUT /api/apps/{id}/state` takes
`{state, base?}` and answers `{state_rev}`; with a `base` that is no longer the
saved revision it answers 409 and keeps what is there. The page also posts
`{jammyHeight}`; the web UI uses a card app only when that is at most 400.

## Home suggestions

`GET /api/intro` returns `{enabled, title, highlight, suggestions}`. `enabled` is
false when custom intros are off, and the client then shows its own. A suggestion
is `{kind, title, why?}` with `session_id` (kind `chat`), `prompt` (kind `idea`,
to put in the message box for the user to send) or `app_id` (kind `app`). They
are written again every few hours. `POST /api/intro` writes others now and
answers 502 if it cannot.

## Voice

`POST /api/transcribe` takes a recording as the raw request body, with its type in
`Content-Type` (`audio/wav`, `audio/mpeg`, `audio/mp4`, `audio/ogg`,
`audio/webm` or `audio/flac`, at most 10 MiB), and returns `{"text": "..."}`.
It uses the audio input model in Settings (503 if none is set) and stores
nothing. A key with the chat scope may call it.

`POST /api/speech` takes `{"text": "...", "voice": "..."}` and streams back
audio from the audio output model in Settings (503 if none is set).

## Updates

| Request | Effect |
| --- | --- |
| `GET /api/update` | `{current, enabled, latest?, newer?, busy?, status?}`. `enabled` is whether the optional updater is running; the rest is filled in only then. `busy` counts chats being answered. `?refresh=1` asks GitHub again (otherwise hourly). |
| `POST /api/update` `{force?}` | Starts an update to the newest release. `409` with `busy` while a chat is being answered, unless `force` is true; `409` if one is already running or the updater is off. Full access only. |

`status` is `{phase, result?, message?, from?, to?, started_at?, finished_at?}`.
`phase` is `idle`, `preparing`, `pulling`, `backing_up`, `restarting`,
`checking` or `rolling_back`. Once it is `idle` again, `result` is `updated`,
`up_to_date`, `refused` (nothing changed), `rolled_back` or `failed`, and
`message` is a sentence for the owner. Jammy restarts part way through, so keep
polling through failed requests.

## Bot block list

Sites that turned Jammy away as a bot, which it no longer visits.
`GET /api/botblocks` returns `[{"host","added_at"}]`, oldest first.
`DELETE /api/botblocks/{host}` takes a site off the list.

## Memory topics

What Jammy remembers about one subject each, beside the always-read `/api/memory`.

| Request | Effect |
| --- | --- |
| `GET /api/memory/topics` | `[{name, description, size, cap}]`, by name. `size` and `cap` are bytes of text. |
| `GET /api/memory/topics/{name}` | The same with `content`. |
| `PUT /api/memory/topics/{name}` `{description, content}` | Creates or replaces a topic. `400` for a bad name, a missing description, text over `cap`, or a 61st topic. |
| `DELETE /api/memory/topics/{name}` | Deletes it. |

## Settings and administration

`/api/settings`, `/api/providers/{name}`, `/api/soul`, `/api/heartbeat`, `/api/memory`,
`/api/skills`, `/api/egress/*`, `/api/mcp*`, `/api/ssh/*`, `/api/secrets`,
`/api/notifications`, `/api/status` and `/api/run` back the web
UI's other screens. Their shapes are typed in [`ui/src/api.ts`](../ui/src/api.ts)
and they are registered in `internal/server/server.go`.

`GET /api/mcp` never returns headers. In `PUT /api/mcp`, a server sent without
`headers` keeps the ones it has while its URL is unchanged; `"headers": {}`
clears them.
