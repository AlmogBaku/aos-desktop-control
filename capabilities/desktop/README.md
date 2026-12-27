# desktop

Gives an agent browsers of its own, and lets you take one over in the chat.

- **It works without a screen** most of the time. That is faster and cheaper. It uses a real screen when a page needs one.
- **It asks when it is stuck.** At a CAPTCHA, a login or a code, the agent shows the page in the chat and says what it needs. Press **Take over**, do it, press **Done, hand back**. The agent goes on from there.
- **It stays logged in** where that is useful. Each use case has its own saved logins; everything else starts clean.
- **You can show it how.** Press **Record**, do the task and explain aloud. The agent reads the steps.
- **While you have control, the agent sees nothing**, not even a screenshot.

It needs the server in this repository running on your machine ([Try it](https://github.com/AlmogBaku/aos-desktop-control#try-it)) and a chat that shows MCP Apps, such as aos-ui.

| Skill | What it is for |
|---|---|
| `desktop` | using a browser, and asking you for help |
| `desktop-segment` | turning a recording into written steps |

| Harness | State |
|---|---|
| Hermes | tried, in aos-ui |
| Others with MCP over HTTP | not tried |

## Use it in your own capability

Your capability says *what* to do on a site. This one brings the browser, the takeover and the saved logins. Declare it in three places.

**1. `CAPABILITY.md`: say that you need it.** aos then downloads it from this repository, shows it to the person, and installs it first.

```yaml
depends:
  capabilities: [AlmogBaku/aos-desktop-control/desktop]
```

**2. Your agent's `AGENTS.md`: give it the skill and the server.** From here on, use the short name `desktop`.

```yaml
skills:
  - desktop/desktop
mcps:
  desktop: desktop/desktop
```

If your capability has no agent of its own, its skills go to the main agent, which already has both. Leave this step out.

**3. Your skill: name the tools as slots**, and give your work its own `logins` name.

```markdown
1. Follow {{skill: desktop/desktop}}. Open the supplier's site with {{tool: desktop/browser_open}}
   and `logins: invoices`.
2. At a login or a CAPTCHA, call {{tool: desktop/ask_human}} with what the person must do, and end your turn.
```

Good to know:

- **Each agent has its own key.** The installer makes it (step 1 of `CAPABILITY.md`). Browsers and logins belong to the agent, so two agents never share a login, even with the same `logins` name.
- **Choose one `logins` name per use case**, such as `invoices`. Leave it out when no login is needed.
- **`ask_human` ends the turn.** The person's message starts the next one. A scheduled job cannot wait for it: let it say in the chat what it needs.
- **What the agent may do on a site is for your capability to say.** This one sets no rules.

Check your package before you share it: `aos-cap mcps <your capability>` must list `desktop` for your agent.
