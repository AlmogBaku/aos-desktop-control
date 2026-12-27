<div align="center">

# aos-desktop

**Desktops and browsers for AI agents, that a person can watch and take over inside the chat**

![MCP](https://img.shields.io/badge/MCP-tools_%2B_app-6d4aff?style=flat-square)
![Go](https://img.shields.io/badge/server-Go-00ADD8?style=flat-square&logo=go&logoColor=white)
![Docker](https://img.shields.io/badge/browsers-Docker-2496ED?style=flat-square&logo=docker&logoColor=white)

[How it works](#how-it-works) • [Quick start](#quick-start) • [Use it](#use-it) • [Settings](#settings) • [Security](#security) • [Development](#development)

</div>

An agent can do most work on a website alone. Then it meets a CAPTCHA, a login or a code sent to your phone. aos-desktop shows you that same browser in the chat. You do the one step, hand it back, and the agent goes on.

- **No screen until one is needed.** The agent works in a browser without a screen. It gets a screen when you want to look, or when a page needs a real mouse.
- **You or the agent, never both.** While you have control, the agent sees nothing, not even a screenshot.
- **Logins that last.** Each use case can keep its own saved logins. Without a name for them, a browser starts clean and saves nothing.
- **Show it how.** Record a task and explain it aloud. The agent gets written steps. The text you type is counted, not saved.
- **Nothing runs at rest.** Each browser is a container of its own. It starts on the first call, and is deleted after 15 minutes without use.
- **On a phone too.** The view fills the screen, and sites show their mobile layout.

> [!NOTE]
> Today the desktop has one program: a browser. The agent controls the whole screen with mouse and keyboard, so other programs, such as a remote desktop client, can follow when a task needs one.

<table>
<tr>
<td width="50%"><img src="docs/ask.png" alt="The agent asks for help: a page with a CAPTCHA, and a Take over button"></td>
<td width="50%"><img src="docs/control.png" alt="The person has control: the same page with a violet border, and a Done, hand back button"></td>
</tr>
<tr>
<td align="center">The agent asks</td>
<td align="center">You do it, and hand back</td>
</tr>
</table>

## How it works

```mermaid
flowchart LR
    agent([Agent]) -- "MCP tools" --> server
    person([You, in the chat]) -- "live view, take over" --> server
    server["<b>server</b><br/>control, logins,<br/>recordings"] -- "starts and deletes" --> b1["browser<br/>container"]
    server --> b2["browser<br/>container"]
    b1 --> filter{{"network filter"}}
    b2 --> filter
    filter --> web([Internet])
```

A takeover, from start to end:

```mermaid
sequenceDiagram
    participant A as Agent
    participant S as aos-desktop
    participant P as You
    A->>S: browser_open (no screen)
    A->>S: ask_human "Solve the CAPTCHA, then hand back"
    S->>P: the live browser, in the chat
    P->>S: Take over
    Note over A,S: every action of the agent is refused
    P->>S: Done, hand back
    S->>A: a message in the chat
    A->>S: browser_read, and goes on
```

## Quick start

You need:

- Linux, and Docker with Compose
- an MCP client that shows [MCP Apps](https://github.com/modelcontextprotocol/ext-apps)
- a domain name with TLS, for the live view

**1. Make the settings file and the data folder.** Then fill in the first part of `.env`: the user, Docker's group, the data folder and the public address.

```bash
cp .env.example .env
sudo install -d -m 700 -o "$(id -u)" -g "$(id -g)" /srv/aos-desktop /srv/aos-desktop/{recordings,state}
```

**2. Build the images.** The browser's image is about 3 GB.

```bash
docker compose build server egress machine
```

**3. Make a key for your client.** The server only gets its hash.

```bash
(umask 077; openssl rand -hex 32 | tr -d '\n' > ~/my-client.key)
echo "my-client:$(sha256sum < ~/my-client.key | cut -d' ' -f1)"
```

Put the printed line in `.env` twice: in `AOS_DESKTOP_MCP_AGENTS` and in `AOS_DESKTOP_MCP_HOSTS`. The first lets the agent use browsers. The second lets the view in the chat take control.

**4. Put a TLS proxy in front of the live view.** With Caddy:

```caddyfile
desktop.example.com {
    @view path_regexp ^/[0-9a-f]{32}/
    route {
        reverse_proxy @view 127.0.0.1:18090
        respond 404
    }
}
```

**5. Start it.**

```bash
docker compose up -d
curl http://127.0.0.1:18090/healthz   # ok
```

**6. Connect your client.** Most clients take something like this:

```json
{
  "mcpServers": {
    "desktop": {
      "type": "http",
      "url": "http://127.0.0.1:18091/mcp",
      "headers": { "Authorization": "Bearer <the key>" }
    }
  }
}
```

A browser can need 15 seconds to start. If your client has a timeout, set it to 120 seconds.

### Which clients work

It uses the MCP Apps standard and nothing special to one client.

| Client | State |
|---|---|
| the reference client of the MCP Apps project | tried: open, take over, hand back |
| aos-ui with Hermes | tried |
| other clients with MCP Apps | not tried; they must let an app show a frame from your domain (`frameDomains`) |
| clients without MCP Apps | the agent can use the browser, but nobody can watch or take over |

The server listens on its own machine only. A client on another machine needs a tunnel or a TLS proxy to port 18091.

> [!TIP]
> For an aos agent, install the capability in [`capabilities/desktop`](capabilities/desktop). It makes the keys, connects the server and adds the skill that tells the agent when to ask you.

## Use it

Ask the agent in the chat:

| You say | What happens |
|---|---|
| "Open example.com and tell me what is on it" | It works without a screen. You see only the answer. |
| "Show me the browser" | The live browser opens in the chat. Double-click it, or press **Take over**, to use it. |
| "Log in to my shop account and check my orders" | At the login it asks you. Then it goes on, and can stay logged in for next time. |
| "Let me show you how I do this" | You take over, press **Record**, do the task and explain it aloud. |

[API.md](API.md) has every tool, the rules that the server keeps, and the format of a recording.

## Settings

The settings are environment variables in `.env`. These are the ones you may want to change:

| Variable | Default | Meaning |
|---|---|---|
| `AOS_DESKTOP_MAX_MACHINES` | `10` | browsers open at once, for everyone together; each needs 1 to 1.3 GB of memory |
| `AOS_DESKTOP_IDLE_TIMEOUT` | `15m` | time without use until a browser is deleted |
| `AOS_DESKTOP_VOICE_KEY` | empty | a file with an OpenAI key, to turn speech into text; empty means no voice |
| `AOS_DESKTOP_RETENTION` | `336h` | time until a recording's pictures and audio are deleted; the written steps stay |

[`.env.example`](.env.example) lists the others.

## Security

> [!WARNING]
> The server controls Docker. Whoever breaks into it controls the host.

- Both ports listen on `127.0.0.1` only. The proxy passes on the live view and nothing else.
- A live view's address is its only key. It is random, and ends 60 seconds after its last use.
- A browser reaches the internet. It does not reach this host, private networks, a tailnet or another browser.
- With one key for the agent and the view, the client keeps the view's tools away from the agent. When the chat and the agent are separate programs, give each its own key, and never give the agent the chat's.
- Saved logins are files in `state/logins`. They stay until you delete them.
- With voice on, the recorded speech goes to OpenAI, or to the service in `AOS_DESKTOP_VOICE_URL`.
- Typed text is not saved, but a recording's pictures can show it.

> [!IMPORTANT]
> A restart of the server closes the open browsers, and typed text is lost. Their names still work, and saved logins stay.

## Development

| Folder | What it is |
|---|---|
| [`server/`](server) | the program that runs all the time: MCP tools, containers, live view, recordings (Go) |
| [`machine/`](machine) | the image of a browser: Camoufox, Selkies and the recorder extension |
| [`console/`](console) | the page that the chat shows around the live view (React) |
| [`egress/`](egress) | the network filter |
| [`capabilities/desktop/`](capabilities/desktop) | the aos capability: the skills, and `desktopctl` |
| [`vectors/`](vectors) | examples of what a recording may hold, shared by the tests |
| [`tools/`](tools) | checks with real containers |

```bash
(cd server && make test lint)
(cd console && bun install && bun run test && bun run build)
(cd machine/extension && bun install && bun run test)
(cd capabilities/desktop/tool && uv run pytest)
tools/test-machine.sh   # the browser helper, inside its image
tools/check.sh          # refusals, network and limits, on a real server
```

> [!CAUTION]
> `tools/check.sh` stops the installed server for about three minutes. Open browsers close.

[DESIGN.md](DESIGN.md) has the design of the console.

---

Private, all rights reserved. Third-party code: [`machine/extension/THIRD_PARTY.md`](machine/extension/THIRD_PARTY.md).
