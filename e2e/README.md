# LiveAgent E2E Tests (Playwright)

End-to-end browser tests for the `ws` WebSocket bridge, adapted from
TasteBud's Playwright harness. There is no real model involved: the
harness server (`server/main.go`) runs the scripted fake session
(`LIVEAGENT_E2E_FAKE=1`) with an echo tool, so the suite is fully
deterministic — no API keys, network, or Gemini quota.

```bash
cd e2e
npm install                      # one-time
npx playwright install chromium  # one-time, if the browser is missing
npm test                         # run all deterministic tests
npm test -- -g "tool call"       # single test by title
```

Playwright auto-starts everything (`webServer` in `playwright.config.ts`):

- builds the harness binary via docker into `e2e/.bin/liveagent-e2e-host`
  (`build-server.mjs`, from `server/main.go`),
- starts it on port 18080 with `LIVEAGENT_E2E_FAKE=1`.

Each test's page load opens a fresh WebSocket (hence a fresh fake script),
and specs synchronize on transcript entries via `tests/helpers.ts` — no
fixed sleeps, order-independent.

The same harness is covered without a browser by a Go test
(`server/server_test.go`, run via `go test ./...` from the repo root).

## Notes

- Tests use **text frames only** (no microphone/audio), matching the
  bridge protocol: `{"text": ...}` in, transcription JSON frames out.
- The fake script: `ping` → `echo` tool call → model text `got:ping`;
  anything else → `echo: <text>`.
- Traces/screenshots are captured on failure (`test-results/`, gitignored).
