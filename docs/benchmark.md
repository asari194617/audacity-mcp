# Runtime benchmark

Measured on an Apple Silicon Mac with macOS 27.3, Audacity 4.0.2 running,
CPython 3.13.18, and Go 1.27.5. Python is the installed console script from
commit 6880b4b. Go is the stripped, universal distribution binary. Both were
launched directly using their MCP entry points, with dependencies already present.

| Measurement (median) | Python | Go |
| --- | ---: | ---: |
| Process start to MCP initialize response | 408.9 ms | 11.9 ms |
| Idle RSS after initialize | 97.5 MiB | 13.7 MiB |
| RSS after one `audacity_status` request | 98.5 MiB | 20.7 MiB |

The harness warms each executable once, then starts each in a fresh process
15 times, alternating their order. It samples RSS with `ps` after a 100 ms pause
following initialization and again after the status call. RSS includes shared
pages. Setup, first downloads, audio processing, and Audacity's GUI process are
outside these measurements.

```sh
python3 scripts/benchmark.py \
  --python-exe /path/to/python-checkout/.venv/bin/audacity-desktop-mcp \
  --go-exe "$PWD/dist/audacity-cli" --runs 15
```
