<!-- Created by Codex under Jacob's direction, Glowbom Labs. -->

# Local Glowbom account bridge

This optional bridge lets a local client reuse the Glowbom CLI account. It does
not change the account requirements for the rest of OSS, OpenCode authentication,
Buzz identity, or generation billing.

Build or install the updated CLI and restart the updated backend. `glowbom start`
passes its own executable path as `GLOWBOM_CLI_BIN`. When starting the backend
manually, set that variable to an absolute path or put the updated `glowbom` on
PATH. The CLI and backend keep using the same account API configuration and
credential store.

All endpoints require the local backend bearer token, even when other development
routes have authentication disabled. The normal origin checks also apply. Responses
are marked `Cache-Control: no-store`. Account ID and refresh tokens remain in the
CLI credential store; the bridge never returns them, CLI stderr, or login output.

| Endpoint | Behavior |
| --- | --- |
| `GET /account/status` | Runs `glowbom account --json`, validates version 1, and returns only the allowed status fields. |
| `POST /account/login` | Starts ordinary browser sign-in. Repeated ordinary requests join the same pending attempt. |
| `POST /account/login/review` | Accepts a private invite in the JSON field `reviewCode`. Returns 202 with `state: pending` and `review: true`. The reviewer confirms the account in their browser. Another login in progress returns 409. |
| `GET /account/login` | Returns `idle`, `pending`, `complete`, `failed`, or `canceled`. The `review` field identifies a private review login. After completion, read account status to see the saved account. |
| `POST /account/login/cancel` | Requests cancellation of the active login. Poll until it settles before another credential operation. |
| `POST /account/logout` | Runs `glowbom logout`; returns `signed_out` only on success. This affects the shared local CLI account. |
| `POST /account/project` | Runs `glowbom export --output` into a new folder inside the posted `parent` directory. Returns the created `path`, plus the saved prompt and drawing when `glowbom.json` lists them. This is a one-time download of the current saved project. |

Login opens the browser on the computer running the backend. It is intended for
a local desktop. On a remote machine, use the CLI's existing device login flow
instead. The bridge accepts no executable, credential paths, or arbitrary URLs from
requests. It launches a fixed CLI command without a shell. Project download
accepts only an absolute parent directory, creates a new child folder there,
and returns that folder after checking it contains `glowbom.json`. It never
replaces an existing file or folder. When the manifest lists `promptPath` or
`initialDrawingPath`, the response also includes that prompt text and drawing.
Those paths must stay inside the new folder. The app icon and every other
project file stay on disk and are not returned. A missing prompt or drawing
still leaves the downloaded project usable.

The bridge serializes its credential operations. Status or logout during login
returns 409 with `account_busy`; login itself is bounded to just over five minutes.
Status commands have a 25-second timeout and bounded output. Missing or old CLIs
produce `cli_unavailable` or `cli_update_required`; unknown output does not grant
access. CLI network or credential-store failures remain `unavailable`, distinct
from a confirmed `signed_out` result. The bridge does not cache account results.

Subscription categories are returned unchanged. A consumer must explicitly map
them to its content rules; neither remaining credits nor a browser login alone
proves Premium access. This bridge is not authorization for hosted purchases or
other paid services.

Run the backend tests with `go test ./...`, and concurrency checks with
`go test -race -run TestAccount ./...`. Tests use injected CLI runners and synthetic
responses; they never launch a real account login or read real credentials.
