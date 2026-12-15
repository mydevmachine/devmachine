---
description: "Six things to build on Devmachine Remote: a phone app, a page of your own, a shortcut, an agent that hands out work, a script after an event and a display, each with the calls it makes."
category: Workspaces
level: Intermediate
needs:
  - "A Devmachine Remote that reaches a workspace"
  - "A token for each client"
related:
  - devmachine-remote.md
  - start-claude-from-your-phone.md
  - scheduled-tasks.md
---
# What to build on Devmachine Remote

A Devmachine Remote answers a short list of HTTP calls: list the sessions,
start one, type into one, read one, end one, run one command, and send a
file. That is enough to build your own way into your workspaces. This guide shows six,
with the calls each one makes.

![Six kinds of client, each with its own token, call the Remote inside your tailnet, and the Remote reaches the sessions of the workspaces you allowed](images/remote-uses.svg)

**You need:** a Remote that reaches a workspace. [Reach your workspaces
while your computer is off](devmachine-remote.md) sets one up. Below, the
workspace is `acme`, and every example starts with:

```sh
REMOTE=https://office.example.ts.net:7433
TOKEN=3f6c...
```

The [Remote API](../reference/remote-api.md) lists every call and every
error.

## 1. A phone app

Your agents stop and wait for you while you are away from your desk. An app
on your phone shows which ones wait, what each one asks, and lets you
answer.

| The screen | The call |
| --- | --- |
| Every session, the waiting ones first | `GET /v1/sessions`, sorted by `attention` |
| What one session shows | `GET /v1/workspaces/{workspace}/sessions/{name}/screen` |
| Answer in words | `POST …/input` with `text` |
| Pick option 2 of a menu | `POST …/input` with `{"text": "2"}` |
| Leave a menu, or stop a run | `POST …/input` with `{"keys": ["Escape"]}` or `{"keys": ["C-c"]}` |
| Show the agent a photo | `POST /v1/workspaces/{workspace}/files?name=…`, then `input` with the path it answers |
| Start a new one | `POST /v1/workspaces/{workspace}/sessions` |

Each session says what it runs (`harnesses`), whether it works (`busy`) and
whether it waits for you (`attention`):

```sh
curl -s -H "Authorization: Bearer $TOKEN" "$REMOTE/v1/sessions" |
  jq -r '.workspaces[] | .name as $w | .sessions[] | select(.attention) | "\($w)/\(.name)"'
```

```
acme/checkout-flow
```

- **Keep the token in the phone's keychain**, and pair the phone on its
  own: `devmachine remote pair phone`. A lost phone is then one
  `devmachine remote revoke phone`.
- **The phone has to be in your tailnet.** The Remote has no public
  address, and must never get one.

## 2. A page of your own

The Mac app decides what you see. A page of your own shows only what you
care about: the three sessions of one client, a button per chore, the last
lines of each agent.

Put a small server between the page and the Remote. The server holds the
token and makes the calls; the page talks to the server. A token written
into a page is a token for everyone who opens the page.

```js
import { createServer } from 'node:http'

const remote = process.env.REMOTE
const headers = { Authorization: `Bearer ${process.env.TOKEN}` }

createServer(async (request, response) => {
  if (request.url !== '/sessions') return response.writeHead(404).end()
  const answer = await fetch(`${remote}/v1/sessions?workspace=acme`, { headers })
  response.writeHead(answer.status, { 'Content-Type': 'application/json' })
  response.end(await answer.text())
}).listen(8080, '127.0.0.1')
```

Run it on a machine in your tailnet and publish it there with `tailscale
serve`, never on a public address. Give it a token of its own:
`devmachine remote pair my-page`.

## 3. A shortcut on your phone

One tap, or a sentence to your phone's voice assistant, starts work. On an
iPhone, a shortcut with one **Get Contents of URL** action is enough:

| Field | Value |
| --- | --- |
| URL | `https://office.example.ts.net:7433/v1/workspaces/acme/sessions/fix/input` |
| Method | `POST` |
| Header | `Authorization`: `Bearer 3f6c...` |
| Request body, JSON | `text`: what you dictated |

Put **Dictate Text** before it and the shortcut types what you say into the
session called `fix`. The same call from a terminal:

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"text": "the build is red on main, find out why"}' \
  "$REMOTE/v1/workspaces/acme/sessions/fix/input"
```

A widget on the lock screen, a button on your desk and a tile in a home
automation panel are the same call.

## 4. An agent that hands out work

An agent that plans can give each part of the plan to a coding agent in a
workspace, wait, and read what came out. It starts a session with `claude`
in it, types the task, asks until the session stops working, and reads the
screen:

```sh
call() { curl -s -H "Authorization: Bearer $TOKEN" "$@"; }

call -X POST -d '{"name": "flaky", "directory": "~/dev/acme-web", "command": "claude"}' \
  "$REMOTE/v1/workspaces/acme/sessions"
sleep 10
call -X POST -d '{"text": "Find the flaky test in checkout and fix it. Stop when the suite passes."}' \
  "$REMOTE/v1/workspaces/acme/sessions/flaky/input"

while call "$REMOTE/v1/sessions?workspace=acme" |
  jq -e '.workspaces[0].sessions[] | select(.name == "flaky") | .busy' >/dev/null; do
  sleep 15
done

call "$REMOTE/v1/workspaces/acme/sessions/flaky/screen?lines=80" | jq -r .screen
```

- **`attention` means the coding agent asks something.** Read the screen
  and answer with `input`, or pass the question to a person.
- **End what you started.** `DELETE …/sessions/flaky` ends the session and
  every program in it.
- **The session is an ordinary one.** It shows up in the Mac app while it
  runs, so you can watch it or take it over.

## 5. A script after an event

A deploy finished, a nightly timer fired, a message arrived. A script that
runs then can do one thing in a workspace and know how it ended. `run`
waits for the command and gives back what it printed and its exit code:

```sh
answer=$(curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"command": "cd ~/dev/acme-web && git pull --ff-only && make test", "timeout_seconds": 600}' \
  "$REMOTE/v1/workspaces/acme/run")

if [ "$(printf '%s' "$answer" | jq .exit_code)" != 0 ]; then
  printf '%s' "$answer" | jq -r .output | tail -n 20
fi
```

- **Use `run` when you need the result, a session when the work is long.**
  `run` waits at most 600 seconds and answers `504` when the time runs out.
- **A failed command still answers `200`.** The call worked; the command
  did not. Read `exit_code`.
- **For work on a timer in the workspace itself**, a
  [scheduled task](scheduled-tasks.md) needs no Remote at all.

## 6. A display

A small screen on the wall, or one light on your desk, says how your agents
are doing without a window to open: how many work, how many wait.

```sh
curl -s -H "Authorization: Bearer $TOKEN" "$REMOTE/v1/sessions" |
  jq '[.workspaces[].sessions[]] | {working: map(select(.busy)) | length, waiting: map(select(.attention)) | length}'
```

```json
{"working": 2, "waiting": 1}
```

Turn the light amber when `waiting` is above zero. A workspace that could
not answer carries its own `error` and an empty list, so one machine that
is down does not blank the display.

## What holds for all six

- **One token per client.** `devmachine remote pair <name>` for each, so
  cutting one off leaves the others working.
- **Inside your tailnet only.** Every client above runs on a device in your
  tailnet. Do not publish the Remote, and do not put a proxy with a public
  address in front of it.
- **Ask again; nothing is pushed.** The Remote does not call you when a
  session changes. `/v1/sessions` reaches every workspace on each call, so
  ask every 5 to 15 seconds, not every second.
- **Typing is power.** Text sent to a shell runs as a command in that
  workspace. A client that takes text from outside, such as a chat message,
  must not pass it on unread.
- **Branch on `kind`.** A failed call answers one object with a `kind` and
  a `message`. The message is for a person and can change.

## What none of them can do

A Remote cannot sync, publish a site, change DNS or read a secret from your
keychain, and it reaches only the workspaces you allowed. Those stay on
your own computer. [Devmachine Remote](../how-it-works/devmachine-remote.md)
says why.
