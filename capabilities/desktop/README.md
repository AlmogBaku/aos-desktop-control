# desktop

Gives an agent browsers of its own, and lets you take one over in the chat.

- **It works without a screen** most of the time. That is faster and cheaper. It uses a real screen when a page needs one.
- **It asks when it is stuck.** At a CAPTCHA, a login or a code, the agent shows the page in the chat and says what it needs. Press **Take over**, do it, press **Done, hand back**. The agent goes on from there.
- **It stays logged in** where that is useful. Each use case has its own saved logins; everything else starts clean.
- **You can show it how.** Press **Record**, do the task and explain aloud. The agent reads the steps.
- **While you have control, the agent sees nothing**, not even a screenshot.

It needs the server in this repository running on your machine ([Quick start](https://github.com/AlmogBaku/aos-desktop#quick-start)) and a chat that shows MCP Apps, such as aos-ui.

| Skill | What it is for |
|---|---|
| `desktop` | using a browser, and asking you for help |
| `desktop-segment` | turning a recording into written steps |

| Harness | State |
|---|---|
| Hermes | tried, in aos-ui |
| Others with MCP over HTTP | not tried |
