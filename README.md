# aos-desktop

Browsers and desktops for agents, over MCP, that a person can watch and take over inside the chat.

- **An agent works in a browser.** Without a screen most of the time, and with the mouse and keyboard on a real screen when a page needs it.
- **A person takes over.** For a CAPTCHA, a login or a code, the agent asks. The person does it in the same browser, in the chat, and hands it back.
- **A person shows how.** They record their steps and explain aloud. An agent reads the result: your own agent, or the one that interviews a guest.

Nothing runs until somebody needs it. Each browser is a container of its own, made on the first call and deleted when nobody has used it for 15 minutes.

**All rights reserved.** Private, not open source. Third-party code: `machine/extension/THIRD_PARTY.md`.

## Quick start

You need Linux, Docker with Compose, a chat that shows MCP Apps (such as aos-ui), and a domain name for the live view.

1. Build the images. The browser's image is about 3 GB.
   ```bash
   docker compose build server egress machine
   ```
2. Copy `.env.example` to `.env`, fill in the first part, and make the data folder:
   ```bash
   install -d -m 700 /srv/aos-desktop /srv/aos-desktop/recordings /srv/aos-desktop/state
   ```
3. Make a key for each caller. The file keeps the key, and the printed line goes in `.env`.
   ```bash
   uv tool install --from capabilities/desktop/tool aos-desktopctl
   desktopctl token my-agent --env-file ~/my-agent.env   # AOS_DESKTOP_MCP_AGENTS
   desktopctl token my-chat --env-file ~/my-chat.env     # AOS_DESKTOP_MCP_HOSTS
   ```
4. Put a TLS proxy in front of the live view. With Caddy:
   ```
   desktop.example.com {
       @view path_regexp ^/[0-9a-f]{32}/
       route {
           reverse_proxy @view 127.0.0.1:18090
           respond 404
       }
   }
   ```
5. Start it: `docker compose up -d`. `curl http://127.0.0.1:18090/healthz` answers `ok`.
6. Add `http://127.0.0.1:18091/mcp` to the agent's MCP servers with the agent's key, and to the chat with the chat's key.

For an aos agent, the capability in `capabilities/desktop` does steps 3 and 6 and adds the skill.

## What is in here

| Folder | What it is |
|---|---|
| `server/` | the one program that runs all the time: MCP tools, containers, live view, recordings (Go) |
| `machine/` | the image of a browser container: Camoufox, Selkies, the recorder extension |
| `console/` | the page that the chat shows around the live view |
| `egress/` | the filter that keeps browsers away from this host and private networks |
| `capabilities/desktop/` | the aos capability: when an agent uses what, and `desktopctl` |
| `vectors/` | examples of what a recording may hold; the extension, the server and `desktopctl` test them |
| `tools/` | checks against a running server |

[API.md](API.md) has the tools, the rules and the format of a recording. [DESIGN.md](DESIGN.md) has the console's design.

## Work on it

```bash
cd server && make test lint
cd console && bun install && bun run test && bun run build
cd machine/extension && bun install && bun run test
cd capabilities/desktop/tool && uv run pytest
tools/test-machine.sh    # the browser helper, inside its image
tools/check.sh           # a running server: refusals, network, limits
```

## Good to know

- The server controls Docker. Whoever breaks into it controls the host.
- A container needs 1 to 1.3 GB of memory. Set `AOS_DESKTOP_MAX_MACHINES` to what your host has room for.
- A restart of the server closes the open browsers. Their names still work, and saved logins stay.
- Saved logins are files in `state/logins`. They stay until you delete them.
