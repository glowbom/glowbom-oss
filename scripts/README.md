# Source checks and installation

## Before publishing source

Run `python3 -B scripts/audit-publication.py` from the repository root. Follow the
[publication check guide](PUBLICATION_AUDIT.md) to review findings and understand
what the scan covers. The release workflow runs this check before building CLI
downloads. Account credentials, local logs, generated media, and private Desktop
or production-service source do not belong in this repository.

## CLI installer

On macOS, Linux, and WSL, `install.sh` installs the CLI and OSS files from the
same release. Run `sh scripts/install.sh --from-source` to use a local checkout.
Both methods put the command in `~/.local/bin` by default.

The installer links the command to the new version after the files are ready.
Earlier versions stay on disk so an active session can finish. On native
Windows, the installer downloads the standalone CLI. Use WSL to run the OSS app.

See the [CLI guide](../cli/README.md) for installation paths and the
[OSS guide](../docs/content/docs/glowbom-oss.mdx) for the terminal commands.
