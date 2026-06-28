# FastClaw Runbook

## PProf

`pprof` is disabled by default. Enable it only for controlled debugging, and do not expose it directly to the public internet.

### Enable

Set these environment variables and restart the gateway:

```bash
FASTCLAW_PPROF_ENABLED=true
FASTCLAW_PPROF_ADDR=127.0.0.1:6060
```

Use `127.0.0.1` in production and access it through SSH tunnel, Kubernetes `port-forward`, VPN, or another restricted path.

### Usage

CPU profile:

```bash
go tool pprof "http://127.0.0.1:6060/debug/pprof/profile?seconds=30"
```

Heap profile:

```bash
go tool pprof "http://127.0.0.1:6060/debug/pprof/heap"
```

Goroutine snapshot:

```bash
curl -s "http://127.0.0.1:6060/debug/pprof/goroutine?debug=2" > goroutine.txt
```

Trace:

```bash
curl -o trace.out "http://127.0.0.1:6060/debug/pprof/trace?seconds=10"
go tool trace trace.out
```

### Notes

- Prefer short captures: 10-30 seconds is usually enough.
- `pprof` endpoints can expose stack traces, paths, command-line arguments, and runtime details.
- For LLM latency issues, use `pprof` to rule out local CPU or goroutine blocking. Pair it with request timing logs such as request sent, response headers received, first SSE chunk, and stream done.
