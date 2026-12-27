<div align="center">

# aos-desktop

### Your agent is stuck at a login. Take over, right in the chat.

Give your AI agent a real browser. When it meets a CAPTCHA, a login or a code, it asks you.<br>
You do that one step in the same browser, hand it back, and it goes on.

[![CI](https://github.com/AlmogBaku/aos-desktop/actions/workflows/ci.yml/badge.svg)](https://github.com/AlmogBaku/aos-desktop/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
[![MCP Apps](https://img.shields.io/badge/works_with-MCP_Apps-6d4aff)](https://github.com/modelcontextprotocol/ext-apps)
[![Stars](https://img.shields.io/github/stars/AlmogBaku/aos-desktop?style=social)](https://github.com/AlmogBaku/aos-desktop/stargazers)

**[Try it](#try-it)** • [How it works](#how-it-works) • [Why aos-desktop](#why-aos-desktop) • [Build on it](#build-on-it)

<table>
<tr>
<td width="50%"><img src="docs/ask.png" alt="The agent asks for help: a page with a CAPTCHA, and a Take over button"></td>
<td width="50%"><img src="docs/control.png" alt="The person has control: the same page with a violet border, and a Done, hand back button"></td>
</tr>
<tr>
<td align="center"><b>Your agent asks</b></td>
<td align="center"><b>You do it, and hand back</b></td>
</tr>
</table>

</div>

Agents are good at the boring part of the web: finding, clicking, filling in, checking. Then one login page stops everything, and you do the whole task yourself.

With aos-desktop you do only the ten seconds that need a person.

> ⭐ **Do you want agents that ask for help instead of giving up?** [Star the repo](https://github.com/AlmogBaku/aos-desktop) to follow along, and so that others find it.

## How it works

**1. You ask for something.** "Check when my order arrives."

**2. Your agent gets to work.** It opens the shop in its own browser, out of your way. There is nothing to watch.

**3. It meets a login, and asks you.** The page appears in your chat, live, with one line that says what it needs: *Log in, then hand back.*

**4. You take over.** Double-click and type, as in any browser. Your password goes into the page, never into the chat. The agent cannot see or do anything until you finish.

**5. You hand back, and it goes on.** "Your order arrives on Thursday." If you let it stay logged in, it often does not have to ask next time.

### You can also show it how

Some tasks are easier to show than to explain. Press **Record**, do the task once and say aloud what you are doing. Your agent gets it as written steps, and tells you what it understood.

## Why aos-desktop

- 🤝 **You and your agent share one browser.** No second window, no copied cookies, no starting again.
- 🔒 **Your secrets stay out of the chat.** You type them in the page. While you have control, the agent does not even get a screenshot.
- 🔑 **Log in once.** Each kind of task can keep its own logins, apart from the others.
- 📱 **Help from your phone.** The view fills the screen, and sites show their mobile layout.
- 🪶 **Nothing runs until you need it.** Each task gets a fresh browser, which is deleted when nobody uses it.
- 🧩 **Not tied to one chat.** It is built on the open [MCP Apps](https://github.com/modelcontextprotocol/ext-apps) standard, so your client and your agent are your choice.
- 🏠 **It is yours.** It runs on your own server, and is open source.

## Try it

You need a Linux server with Docker, an MCP client that shows MCP Apps, and a domain name for the live view.

**1. Make the settings file and the data folder.** Then fill in the first part of `.env`: the user, Docker's group, the data folder and the public address.

```bash
git clone https://github.com/AlmogBaku/aos-desktop.git && cd aos-desktop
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

**7. Ask your agent:**

> Open https://www.google.com/recaptcha/api2/demo, and ask me to solve the CAPTCHA.

The page appears in the chat. Double-click it, solve the CAPTCHA, and hand it back.

Did it work? [Give it a star ⭐](https://github.com/AlmogBaku/aos-desktop). Did it not? [Open an issue](https://github.com/AlmogBaku/aos-desktop/issues/new) and say which client you use.

<details>
<summary><b>Which clients work?</b></summary>

| Client | State |
|---|---|
| the [reference client](https://github.com/modelcontextprotocol/ext-apps/tree/main/examples/basic-host) of MCP Apps | tried: open, take over, hand back |
| [aos-ui](https://github.com/AlmogBaku/aos-ui) with Hermes | tried: everything |
| other clients with MCP Apps | not tried yet; they must let an app show a frame from your domain (`frameDomains`) |
| clients without MCP Apps | the agent can use the browser, but you cannot watch or take over |

The server listens on its own machine only. A client on another machine needs a tunnel or a TLS proxy to port 18091.

</details>

<details>
<summary><b>What should I know about security?</b></summary>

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

[SECURITY.md](SECURITY.md) says how to report a problem.

</details>

> [!NOTE]
> The project is young. It has run on ARM64 Linux only so far. The desktop has a browser today; other programs can follow when a task needs one. [Tell us](https://github.com/AlmogBaku/aos-desktop/issues/new) which one you need.

## Build on it

Do you build an agent that collects invoices or books appointments? Use this for its browser, its logins and its "ask a person" button.

- **An [aos](https://github.com/AlmogBaku/aos) capability** adds `AlmogBaku/aos-desktop/desktop` to its `depends`. [The guide](capabilities/desktop/README.md#use-it-in-your-own-capability) has a complete example.
- **Any other agent** connects to the MCP server. [The skill](capabilities/desktop/skills/desktop/SKILL.md) has instructions that you can copy.

[API.md](API.md) has every tool and setting.

## Join in

[CONTRIBUTING.md](CONTRIBUTING.md) shows how the code is organized and how to check a change. Try it with a client that is not in the list above, and tell us what happened: that helps most now.

If you like the idea, [**star aos-desktop ⭐**](https://github.com/AlmogBaku/aos-desktop).

---

[Apache License 2.0](LICENSE). Uses [Camoufox](https://github.com/daijro/camoufox), [Selkies](https://github.com/selkies-project/selkies) and [other open source](machine/extension/THIRD_PARTY.md).
