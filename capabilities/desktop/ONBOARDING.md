---
questions:
  - id: server_url
    prompt: Where does the desktop server listen? (keep http://127.0.0.1:18091/mcp unless you moved it)
    type: string
    required: true
---

# desktop onboarding

One question. Offer `http://127.0.0.1:18091/mcp` as the default. Then ask which agents get a browser
of their own; each needs a token (CAPABILITY.md, step 2).
