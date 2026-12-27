---
id: desktop
version: 0.1.0
tags: [infra]
summary: A browser of the agent's own that the person can watch and take over in the chat for a CAPTCHA, a login or a code, and the recordings a guest makes on a hosted desktop.
mcps:
  desktop:
    url: "{{mod: server_url}}"
    headers:
      Authorization: "Bearer ${AOS_DESKTOP_MCP_TOKEN}"
---

# desktop — installer's briefing

The server is a prerequisite: a Docker stack that runs from a clone of this capability's
repository (its `README.md`, Quick start). `curl -fs http://127.0.0.1:18090/desktop/healthz` answers
when it is up. If it does not, stop and say so. Do not start it, or change its `.env`, without the
person's yes.

1. **The tool.** `uv tool install --from <capability dir>/tool aos-vncctl` puts `vncctl` on PATH.
   Record the resolved binary as an `--artifact`; removal is `uv tool uninstall aos-vncctl`.
2. **The server, per agent.** Register it per the cheat-sheet's `mapping.mcp` for each agent
   `aos-cap mcps` lists. The token decides which browser the agent gets, so each agent needs its own:
   `vncctl token <agent name> --env-file <that agent's .env>` writes the secret and prints one
   `<name>:<hash>` line. The person adds that line to `AOS_DESKTOP_MCP_AGENTS` in the stack's `.env`,
   adds `<name>=/var/lib/aos-desktop/browser/<n>` to `AOS_DESKTOP_BROWSERS`, and restarts the
   recorder with `docker compose up -d recorder`. Never print the token.
3. **The chat.** The live view needs a chat that shows MCP Apps. A chat that reads the view itself
   (aos-ui on Hermes) needs its own token, listed in `AOS_DESKTOP_MCP_HOSTS`, as the `Authorization`
   header of the server `desktop` in its MCP Apps settings. Without such a chat the browser tools
   work, but nobody can take over: say so in the install summary.
4. **Skills.** `desktop` goes to every agent that browses. {{skill: segment}} goes to the agent that
   reads guests' recordings; leave it out when no guest is recorded.
5. **Check.** The agent opens `https://example.com`, reads it, and calls {{tool: desktop/browser_show}}.

## Contracts to preserve

- An agent never gets a host token: with it the agent could take control back from the person.
- One browser belongs to one agent. Its profile volume holds that agent's logins.
- This capability sets no rules on what an agent may do on a site. Those belong to the agent.
