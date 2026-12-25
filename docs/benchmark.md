# Runtime benchmark

Historical startup and idle measurements were made on an Apple Silicon Mac
with macOS 27.3, CPython 3.13.18, and Go 1.27.5, before the launcher became
headless-only. Python was the installed console script from commit 6880b4b.
Go was the stripped, universal distribution binary. Both were launched
directly using their MCP entry points, with dependencies already present.

| Measurement (median) | Python | Go |
| --- | ---: | ---: |
| Process start to MCP initialize response | 408.9 ms | 11.9 ms |
| Idle RSS after initialize | 97.5 MiB | 13.7 MiB |

The Go harness warms each executable once, then starts each in a fresh
process 15 times, alternating their order. It samples RSS with `ps` after a
100 ms pause following initialization and again after a `tools/list` request.
RSS includes shared pages. Run the harness to obtain current tool-discovery
and startup measurements. Setup and audio processing are outside these
measurements. Running the comparison requires an installed copy of the
historical Python executable with its dependencies.

```sh
go run ./devtools/benchmark \
  --python-exe /path/to/python-checkout/.venv/bin/audacity-desktop-mcp \
  --go-exe "$PWD/dist/audacity-cli" --runs 15
```
