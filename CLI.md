# glowbom CLI

Terminal-first CLI for Glowbom OSS. Starts the Go backend and web UI, opens the browser, and manages the full local dev workflow from one command.

## Install

### From GitHub Releases

On macOS, Linux, or WSL, install Glowbom for your account:

```sh
curl -fsSL https://raw.githubusercontent.com/glowbom/glowbom-oss/main/scripts/install.sh | sh
```

The default command directory is `~/.local/bin`. If that directory is missing
from your PATH, follow the installer's instructions. Then run `glowbom start`.
To choose another directory for the command:

```sh
curl -fsSL https://raw.githubusercontent.com/glowbom/glowbom-oss/main/scripts/install.sh | GLOWBOM_INSTALL_DIR="$HOME/bin" sh
```

### Build from source

From the OSS root, run `sh scripts/install.sh --from-source`. This uses
the code in your checkout. Keep the checkout in place.

## Commands

### `glowbom start`

Start the local backend and open the web interface in your browser.

```sh
glowbom start                    # Launch from any folder after installation
glowbom start /path/to/project   # Start Glowbom OSS and print a project path hint
```

What it does:
1. Checks that the selected local ports are free
2. Builds and starts the Go backend
3. Runs `bun install` in `web/` if `node_modules/` is missing
4. Starts the web dev server (`bun run dev` in `web/`)
5. Waits for the web server to be ready, then opens the browser
6. If a project path is given, prints the path so you can load it in the UI

Port checks consider only listening servers. Browser or editor connections left
over from a previous run do not block startup. If another server owns one of
the ports, stop that server or choose different ports.

Press Ctrl+C to stop both servers.

**Argument parsing:**
- If a positional arg is given and it is an existing directory, it is treated as the project path
- If it is not an existing directory, the command exits with an error

The installed CLI finds its backend and web files beside its executable. When
you run the CLI directly from source, it can find them in the checkout.

### `glowbom doctor`

Check that required tools are installed.

```sh
glowbom doctor
```

The command looks for Go, Bun, a supported coding agent, and the OSS runtime.
It returns exit code 1 if a required dependency is missing.

### `glowbom version`

```sh
glowbom version
```

Prints version, commit hash, and build date. These are injected at build time via ldflags.

## Local Development

```sh
cd cli

# Build
go build -o glowbom .

# Build with version info
go build -ldflags "-s -w \
  -X main.version=v0.1.0 \
  -X main.commit=$(git rev-parse --short HEAD) \
  -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o glowbom .

# Run
./glowbom version
./glowbom doctor
./glowbom start

# Vet
go vet ./...
```

## Rename compatibility

`glowbom code` remains available as a deprecated alias for `glowbom start`. Existing `GLOWBY_*` configuration variables remain accepted, but new setup should use `GLOWBOM_*`. Release archives ship only the `glowbom` binary.

## Releases

Releases are built automatically by GitHub Actions when a tag matching `v*` is pushed.

```sh
git tag v0.1.0
git push origin v0.1.0
```

The workflow builds binaries for:
- macOS (amd64, arm64)
- Linux (amd64, arm64)
- Windows (amd64, arm64)

Archives are uploaded to the GitHub Release page.

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | Command or dependency failure |
| 2 | Usage error (unknown command, bad args) |
