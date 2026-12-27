# Contributing

Thank you for helping. For anything larger than a small fix, please open an issue first, so that we agree on the idea before you write the code.

## How it is built

```mermaid
flowchart LR
    agent([Agent]) -- "MCP tools" --> server
    person([You, in the chat]) -- "live view, take over" --> server
    server["<b>server</b><br/>control, logins,<br/>recordings"] -- "starts and deletes" --> b1["browser<br/>container"]
    server --> b2["browser<br/>container"]
    b1 --> filter{{"network filter"}}
    b2 --> filter
    filter --> web([Internet])
```

| Folder | What it is |
|---|---|
| [`server/`](server) | the program that runs all the time: MCP tools, containers, live view, recordings (Go) |
| [`machine/`](machine) | the image of a browser: Camoufox, Selkies and the recorder extension |
| [`console/`](console) | the page that the chat shows around the live view (React) |
| [`egress/`](egress) | the network filter |
| [`capabilities/desktop/`](capabilities/desktop) | the aos capability: the skills, and `desktopctl` |
| [`vectors/`](vectors) | examples of what a recording may hold, shared by the tests |
| [`tools/`](tools) | checks with real containers |

[API.md](API.md) is the contract: tools, rules and recordings. [DESIGN.md](DESIGN.md) is the design of the console.

## Run the checks

You need Go, [Bun](https://bun.sh), [uv](https://docs.astral.sh/uv/) and [golangci-lint](https://golangci-lint.run).

```bash
(cd server && make test lint)
(cd console && bun install && bun run test && bun run build)
(cd machine/extension && bun install && bun run test)
(cd capabilities/desktop/tool && uv run pytest)
```

These two need Docker and the built images:

```bash
tools/test-machine.sh   # the browser helper, inside its image
tools/check.sh          # refusals, network and limits, with real containers
```

`tools/check.sh` stops the server on your machine for about three minutes. Open browsers close.

## What makes a change easy to accept

- It does one thing, and is as small as it can be.
- A change in behaviour comes with a test, and with the matching line in [API.md](API.md).
- Tests and examples use made-up data only.
- It works with any MCP client. Nothing depends on one chat or one agent.

By sending a change, you agree that it is under the [Apache License 2.0](LICENSE).
