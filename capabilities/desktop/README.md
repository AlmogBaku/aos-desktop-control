# desktop

Gives an agent a browser of its own, and lets you take it over in the chat.

- **It asks when it is stuck.** At a CAPTCHA, a login or a code, the agent opens its live page in the chat and says what it needs. Press **Take over**, do it, press **Hand back**. The agent goes on from the same page.
- **It stays logged in.** Each agent has its own browser profile, so you log in once.
- **While you have control, the agent sees nothing**, not even a screenshot.

It needs the server in this repository running on your machine ([Quick start](https://github.com/AlmogBaku/aos-desktop#quick-start)) and a chat that shows MCP Apps, such as aos-ui.

| Skill | What it is for |
|---|---|
| `desktop` | using the browser, and asking you for help |
| `desktop-segment` | turning a guest's screen recording into written steps |

| Harness | State |
|---|---|
| Hermes | see the repository's release notes |
| Others with MCP over HTTP | not tried |
