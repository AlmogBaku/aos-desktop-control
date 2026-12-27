# aos-recorder

The recording proxy for the aos-desktop workspace console.

One binary, two loopback listeners (`../API.md` §1): the public one on
`127.0.0.1:<AOS_DESKTOP_PORT>` (default 18090) serves only the WS↔RFB relay and healthz; the
MCP server on `127.0.0.1:<AOS_DESKTOP_MCP_PORT>` (default 18091) serves `open_desktop`, the
app-only tools and the `ui://desktop/console` resource.

## Configuration

All configuration is read from `AOS_DESKTOP_*` environment variables. No config files,
no `.env` loading.

| Environment variable | Default | Meaning |
|---|---|---|
| `AOS_DESKTOP_PORT` | 18090 | bind port (127.0.0.1) |
| `AOS_DESKTOP_WORKSPACES` | `/var/lib/aos-desktop/ws/1,/var/lib/aos-desktop/ws/2` | workspace shared-volume dirs |
| `AOS_DESKTOP_CONSOLE_DIR` | — (required) | built console `index.html` |
| `AOS_DESKTOP_RECORDINGS_DIR` | `/var/lib/aos-desktop/recordings` | recording output |
| `AOS_DESKTOP_MCP_PORT` | 18091 | MCP bind port (127.0.0.1) |
| `AOS_DESKTOP_MCP_CLIENTS` | — (required) | interviewer callers, `name:sha256hex` comma list |
| `AOS_DESKTOP_MCP_HOSTS` | — | MCP Apps host callers, same format |
| `AOS_DESKTOP_PUBLIC_ORIGIN` | — (required) | public origin of the ws listener |
| `AOS_DESKTOP_POOL_SIZE` | 2 | workspace pool size |
| `AOS_DESKTOP_IDLE_MINUTES` | 30 | lease idle timeout |
| `AOS_DESKTOP_RETENTION_DAYS` | 14 | recording retention |

## Build

```bash
go build ./...
go test ./...
```
