# aos-desktop

Remote screens inside the chat, over MCP and MCP Apps. Two uses share one server:

- **An agent browses, a person takes over.** Each agent has its own browser with its own logins. When it meets a CAPTCHA, a login or a code, it asks; the person takes over the same page in the chat, does it, and hands it back.
- **A guest shows, we record.** An interview's guest works on a hosted desktop in the chat, and the recorder writes down the steps, with values removed.

**All rights reserved.** Private, not open source. Provenance of vendored third-party code: `workspace/extension/THIRD_PARTY.md`.

Design and threat model: `API.md` is the contract (routes, trust model, workspace grammar, layer schemas, redaction, network); the approving plan lives outside this repo.

## Quick start

Copy `.env.example` to `.env`. Make a token per caller with `vncctl token <name> --env-file <file>` (`uv tool install --from capabilities/desktop/tool aos-vncctl`): the file keeps the secret, and the printed line goes in `.env`.

For agents:

```bash
docker compose up -d --build browser-1 recorder
```

For guests, with `CAMOUFOX_DIR` set to an unpacked Camoufox 135 release:

```bash
docker compose up -d --build workspace-1 workspace-2 recorder
```

Then add `http://127.0.0.1:18091/mcp` to the agent's MCP servers with its token, and to the chat host with a host token. The chat reaches the live picture at `AOS_DESKTOP_PUBLIC_ORIGIN`, so point that https address at port 18090. It must be an address of its own (another host name or port): the chat refuses an app that connects to the chat's own address.

## Stack layout

| Directory | Owner | What it is |
|---|---|---|
| `workspace/image/` | this packet | Dockerfile, entrypoint, openbox config, camou-config |
| `workspace/supervisor/` | Fable | Go supervisor + shim binaries |
| `workspace/extension/` | Fable | Recording WebExtension source |
| `workspace/policies/` | this packet | policies.json, autoconfig.cfg, native-messaging manifest |
| `workspace/seccomp.json` | this packet | Docker seccomp profile (moby default + CLONE_NEWUSER) |
| `browser/` | | An agent's browser: image and service |
| `capabilities/desktop/` | | The aos capability: skills, `vncctl`, install briefing |
| `recorder/` | Fable | Go server: MCP tools, control gate, live view, recordings |
| `compose.yaml` | this packet | egress filter, fixture, two guest desktops, two agent browsers, recorder |

## Egress filter

Each workspace sits on its own Docker bridge with a fixed subnet (`ws1net` 172.30.1.0/24,
`ws2net` 172.30.2.0/24; agents' browsers `br1net` 172.30.3.0/24, `br2net` 172.30.4.0/24). The `egress` compose service (host network, `NET_ADMIN`, no Docker
socket) keeps two chains, `AOS-DESKTOP-FWD` (jumped from `DOCKER-USER`: workspace → link-local
169.254.0.0/16, RFC1918 and the tailnet rejected) and `AOS-DESKTOP-IN` (jumped from `INPUT`: workspace → host
rejected), checked every 5 s and rebuilt atomically only on drift. The supervisor verifies the effect at every
reset (`egress_denied` in the report); a workspace that can reach its gateway is `broken`.
The rules are REJECT (`icmp-host-unreachable`) so the browser fails fast on blocked destinations.
