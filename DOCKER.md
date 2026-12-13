# Running the demo image locally with Docker

The published image is **`siuyin/liveagent-demo`** on Docker Hub (built from
[`cmd/01-quick_start/Dockerfile`](cmd/01-quick_start/Dockerfile) — see
[Docker](README.md#docker) in the main README for how it is built and pushed).
It runs the `cmd/01-quick_start` browser voice app, listening on port **8080**
(configurable via `PORT`). Secrets are supplied as runtime environment
variables; nothing is baked into the image.

## Real mode (Gemini Live + Tavily)

Both API keys are **required** — the container exits at startup naming whichever
variable is missing.

Preferred: put the keys in a local env file (plain `KEY=value` lines, no
`export`), keep it out of git, and pass it with `--env-file`:

```bash
# .env.local  (local only — do not commit; chmod 600 .env.local)
GEMINI_API_KEY=your-gemini-api-key
TAVILY_API_KEY=your-tavily-api-key
```

```bash
docker run --rm --name liveagent-demo \
  --env-file .env.local \
  -p 8080:8080 \
  siuyin/liveagent-demo:latest
```

Then open <http://localhost:8080> and allow microphone access. You should see
`[quick-start] listening on :8080 (Using Live API)` in the container log.
Stop with `Ctrl-C` (or `docker stop liveagent-demo` from another terminal).

Inline `-e` also works (note: values then appear in your shell history and
`docker inspect`):

```bash
docker run --rm --name liveagent-demo \
  -e GEMINI_API_KEY=your-gemini-api-key \
  -e TAVILY_API_KEY=your-tavily-api-key \
  -p 8080:8080 \
  siuyin/liveagent-demo:latest
```

## Fake mode (offline, no keys)

```bash
docker run --rm --name liveagent-demo \
  -e LIVEAGENT_FAKE_LIVE=1 \
  -p 8080:8080 \
  siuyin/liveagent-demo:latest
```

Runs fully offline against the scripted fake session: typed text is echoed
back, and `search <query>` exercises the `tavily_search` tool flow against a
stub. The log line reads `(Using Fake API)`. Transcripts only — no audio out.

## Environment variables

| Variable | Required | Purpose |
|----------|----------|---------|
| `GEMINI_API_KEY` | real mode | Gemini Live API key |
| `TAVILY_API_KEY` | real mode | Tavily search API key |
| `LIVEAGENT_FAKE_LIVE` | no | Set to `1` for the offline fake session (neither key needed) |
| `PORT` | no | Port the app listens on inside the container (default `8080`); must match the container side of `-p` |
| `LIVEAGENT_LIVE_MODEL` | no | Overrides the Live model (default `gemini-4-live`) |
| `LIVEAGENT_LIVE_VOICE` | no | Overrides the voice (default `Elio`) |
| `TAVILY_BASE_URL` | no | Overrides the Tavily endpoint (default `https://api.tavily.com/search`) |

Example with a custom container port (host port `8081` → container `9000`):

```bash
docker run --rm --name liveagent-demo \
  --env-file .env.local \
  -e PORT=9000 \
  -p 8081:9000 \
  siuyin/liveagent-demo:latest
# then open http://localhost:8081
```

## Hardened run (optional)

The image already runs as the distroless `nonroot` user (uid 65534, no shell —
so `docker exec` into it is unavailable by design). The app writes no files,
so you can also run it read-only with all capabilities dropped:

```bash
docker run -d --name liveagent-demo --read-only --cap-drop=ALL \
  --restart unless-stopped \
  --env-file .env.local \
  -p 8080:8080 \
  siuyin/liveagent-demo:latest

docker logs -f liveagent-demo      # follow logs
docker stop liveagent-demo         # stop it later
```

## Troubleshooting

- **`GEMINI_API_KEY is not set` / `TAVILY_API_KEY is not set`** — the variable
  is absent from the container environment; check the `--env-file` path and
  that the file uses bare `KEY=value` lines.
- **Port already allocated** — something else is on host port 8080; use another
  host port, e.g. `-p 8081:8080`, and open <http://localhost:8081>.
- **No microphone / “Mic unavailable” badge** — browsers expose the microphone
  only in secure contexts: use `http://localhost` (as above) or HTTPS. A LAN IP
  over plain HTTP gets a text-only session.
- **Verify what is serving**: `curl -s http://localhost:8080/ | grep -o '<title>[^<]*'`
  should print the LiveAgent page title.
