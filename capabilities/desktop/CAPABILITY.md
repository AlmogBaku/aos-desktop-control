---
id: desktop
version: 0.2.0
tags: [infra]
summary: Browsers for the agent, mostly without a screen, that the person can watch and take over in the chat for a CAPTCHA, a login or a code; and recordings in which a person shows how a task is done.
mcps:
  desktop:
    url: "{{mod: server_url}}"
    headers:
      Authorization: "Bearer ${AOS_DESKTOP_MCP_TOKEN}"
---

# desktop — installer's briefing

The server is a prerequisite: a Docker stack that runs from a clone of this capability's
repository (its `README.md`, Quick start). `curl -fs http://127.0.0.1:18090/healthz` answers when it
is up. If it does not, stop and say so. Do not start it, or change its `.env`, without the person's
yes.

1. **The tool.** `uv tool install --from <capability dir>/tool aos-desktopctl` puts `desktopctl` on PATH. It
   makes the tokens of step 2, and reads guests' recordings. Record the resolved binary as an
   `--artifact`; removal is `uv tool uninstall aos-desktopctl`.
2. **The server, per agent.** The token decides whose browsers and logins an agent sees, so every
   agent has its own. `<name>` is the agent's own name in the harness (a Hermes profile's name, not
   `main`), unique on this server.
   1. `desktopctl token <name> --env-file <that agent's .env>` writes the secret and prints a
      `<name>:<hash>` line. Never print the token. An agent cloned from another one carries that
      agent's token: add `--rotate`.
   2. In the `.env` of the stack's clone, add that line to `AOS_DESKTOP_MCP_AGENTS`. Show it and get
      a yes before you write it.
   3. `docker compose up -d server` in the clone, before any test: a new token works only then. It
      closes the browsers that are open, so ask first when others use the server.
   4. Register the server per the cheat-sheet's `mapping.mcp` for each agent `aos-cap mcps` lists,
      with the header exactly as declared: `${AOS_DESKTOP_MCP_TOKEN}` stays a name. A tool can take
      15 seconds, the time a browser needs to start: give the server a timeout of 120 seconds where
      the harness has one.
3. **The chat.** The live view needs a chat that shows MCP Apps, and a public address of its own
   (`AOS_DESKTOP_PUBLIC_URL`, Quick start). A chat that reads the view itself (aos-ui on Hermes)
   needs its own token, listed in `AOS_DESKTOP_MCP_HOSTS`, as the `Authorization` header of the
   server `desktop` in its MCP Apps settings. Without such a chat the browser tools work, but nobody
   can take over: say so in the install summary. A guest's chat also needs `desktop` among the
   servers its gateway lets guests see (harness-gw: `guest.appServers`).
4. **Skills.** Link both. {{skill: segment}} acts only on a recording.
5. **Check**, in a new session: the agent opens `https://example.com`, reads it, and calls {{tool: desktop/browser_show}}.
   No tools → the server was down when the harness first tried it. Hermes retries by itself within
   about ten minutes. After an upgrade, a harness that keeps the old tool list fails with a schema
   error: take the server's entry out, wait until the harness has noticed, and put it back.

## Contracts to preserve

- An agent never gets a host token: with it the agent could take control back from the person.
- `logins` names belong to the use case, not to the server: a capability that needs a login names it.
- This capability sets no rules on what an agent may do on a site. Those belong to the agent.
