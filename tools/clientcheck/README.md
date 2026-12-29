# clientcheck — drive the real web client against a running server

A reproducible, end-to-end check of a **running** Voyage stack from the player's
side: it opens the actual web client in a headless browser, registers a new
account, accepts the terms, picks a world and channel, creates a character, enters
the world, and then presses **Jump (Alt)** and **Attack (Ctrl)** and reports whether
the character actually did either.

It exists because some bugs only show up through the real client (the canvas login
scene, the WZ-driven UI, the keymap the server sends), and because "can a player
play?" is the check that matters. It caught, for example, the Go server sending an
empty keymap so a fresh character had no keys at all.

## Requirements

- a running stack: the game server(s) and the web client (`http://localhost:3000`)
- Node ≥ 20 and a Chromium — Playwright's cached one is found automatically, or set
  `CHROME_PATH`, or `npx playwright install chromium`

## Run

```sh
cd tools/clientcheck
npm install

# against the Go server (login 8485, relayed as "goserver")
node run.mjs

# against the Java server
SERVER=gameserver node run.mjs

# watch it, or point it somewhere else
HEADED=1 node run.mjs
CLIENT_URL=http://localhost:3000 SERVER=goserver OUT=/tmp/cc node run.mjs
```

It exits non-zero when the character cannot act, and writes one screenshot per step
plus `result.json` into `OUT` (default `/tmp/clientcheck`) so a failure can be looked
at rather than guessed at.

## What it checks, and how

| # | Step | How it is driven |
|---|---|---|
| 1 | login (a **new** ID auto-registers) | the two DOM fields + the canvas **Log in** button |
| 2 | Terms of Service | scroll the TOS to its end, then **OK** |
| 3 | gender | **OK** |
| 4 | world & channel | click the Scania board, **CH.1**, **Enter Channel** |
| 5 | create a character | **Create a character** → **Select** (Explorer) → name → **OK** → appearance **OK** |
| 6 | enter the world | click the new character, then **Start** |
| 7 | close the "Basic Actions" tutorial popup | **OK** (it takes focus and swallows keys until closed) |
| 8 | focus the canvas | blur any text field — the client ignores keys whose target is an `<input>` |
| 9 | **jump / attack** | press **Alt** / **Ctrl** and watch the character (y drops, or an attack starts) |

The scene coordinates in `AT` are for a fixed **1100×700** viewport, which is why the
viewport is pinned; the client's canvas layout is otherwise stable.

## Output

`result.json` has `ok`, the config used (password omitted), the observed state
(`map`, `level`, `job`, `hp`, `uiLocked`, `uiDisabled`, `fieldLimit`, `jumpAllowed`,
`jumped`, `attacked`), any page errors, and the screenshot paths.

## Notes

- **New account each run** (a random ID), so it never touches an existing character.
- It talks to whichever server `SERVER` names; both the Java and the Go server show
  the same client behaviour, which is what makes it useful as a differential check.
- The **Basic Actions** popup and the empty-keymap problem are *client-visible
  symptoms*: if the character cannot act, look at the `08`/`09` screenshots first.
