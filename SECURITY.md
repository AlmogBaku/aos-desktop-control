# Security

## Report a problem

Please do not open a public issue. Use [**Report a vulnerability**](https://github.com/AlmogBaku/aos-desktop-control/security/advisories/new) on the Security tab. Say what an attacker can do, and how to repeat it.

Only the newest version on `main` gets fixes.

## What the server must hold

A report that breaks one of these is always welcome:

- A browser container reaches only the internet: not the host, private networks or another container.
- While a person has control, the agent can neither act nor see.
- An agent uses only its own browsers, logins and recordings.
- A live view opens only with its own random address, and that address ends.
- Typed text, cookies and keys are never in a recording's text or in the logs.

## What it does not protect against

- The server controls Docker. Whoever controls the server controls the host.
- A recording's pictures can show what was typed.
- It sets no rules on what an agent may do on a website.
