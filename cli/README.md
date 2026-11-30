# Glowbom CLI

The CLI starts the local Glowbom OSS workflow and checks its tools with `glowbom doctor`. See the [main README](../README.md) for setup.

## Terminal availability and uninstall

On macOS, Linux, and WSL, install the CLI for your user account:

```sh
curl -fsSL https://raw.githubusercontent.com/glowbom/glowbom-oss/main/scripts/install.sh | sh
```

The installer puts the `glowbom` command in `~/.local/bin` with a link to
the matching OSS release under `${XDG_DATA_HOME:-$HOME/.local/share}/glowbom/oss`.
Use `GLOWBOM_INSTALL_DIR` to choose another command directory. If needed, the
installer prints a command to add that directory to your PATH. PATH is the
list of folders your shell searches for commands.
To keep the printed `export` command for new terminals, add it to your shell's
startup file, such as `~/.zshrc` for zsh.

Install Go and Bun, then run `glowbom start` from any folder. To run your
checkout's version, use `sh scripts/install.sh --from-source` from the OSS
root and keep the checkout in place.
The Mac Desktop app includes a private CLI for its own use. Installing the app
does not add `glowbom` to Terminal.

Preview removal before uninstalling:

```sh
glowbom uninstall --dry-run
glowbom uninstall
```

The command shows the exact paths and asks you to type `uninstall` to confirm.
Press Enter to cancel. `--yes` confirms removal without an interactive prompt.
A standalone CLI removes its own executable and the symbolic link used to run it.
Its supporting OSS files stay in the per-user installation folder.
Other installations remain available. Homebrew installations require removal
through Homebrew. On Windows, close the CLI and remove it with File Explorer
or its package manager.

On a Mac, include installed Desktop apps in the preview:

```sh
glowbom uninstall --desktop --dry-run
glowbom uninstall --desktop
```

This option finds Glowbom Desktop in `/Applications` and `~/Applications`.
The CLI inside a recognized Glowbom.app removes that app without `--desktop`.
Quit Desktop first. The command moves each recognized app into a separate folder
in your Trash. It preserves the complete app bundle and does not stop processes.
Apps with an unreadable or unrecognized identity require removal through Finder.

Projects, saved settings, and sign-ins stay on the computer. After removing
Desktop, the next installation starts setup again. Removing only a standalone
CLI keeps Desktop setup progress unchanged.
Separately installed OpenCode, Codex, and other tools stay installed.
This restarts setup without removing your accounts or making the computer clean.
To remove the CLI's saved Glowbom login, run `glowbom logout` before uninstalling.
The command does not remove shell profile entries or search for other CLI copies.

These uninstall commands are in the current source. Older installed releases
need an updated CLI before they support them.

If `glowbom` is not available in Terminal, use the CLI inside the installed Mac app:

```sh
"/Applications/Glowbom.app/Contents/MacOS/glowbom" uninstall
```

The 4.3.0 uninstaller kept setup progress. The next Desktop update offers one
setup review to existing users. They can choose Finish later and keep working.
Later updates do not repeat that review unless Desktop was uninstalled again.

## Start the local workflow

From this source directory, run:

```sh
go run . start
```

The launcher shows **Building backend from source...** while Go compiles the
backend. A first build can take more than a minute. After compilation succeeds,
**Starting backend...** begins a separate 30-second health check, followed by the web UI.
Compilation errors appear in the terminal, and a failed build leaves any running
Glowbom services available. Press Control-C to cancel or stop the local workflow.

### Separate local instances

`glowbom start` defaults to the public `web/` shell and uses backend port 4569,
web port 4572, agent port 4571, and instance name `oss`. `GLOWBOM_AGENT_PORT`
remains a supported default override. All three services use loopback addresses.

A compatible alternate shell can run beside it:

```sh
glowbom start --web-dir /absolute/path/to/web --backend-port 4591 --web-port 4592 --agent-port 4593 --instance alternate --no-browser
```

The alternate directory must be absolute. Instance names use lowercase letters,
digits, and hyphens, begin with a letter, and contain at most 48 characters.
Ports must be different and between 1 and 65535. The backend comes from the
same installation or checkout as the default web interface.
`--no-browser`, `--show-local-auth`, and the `code` alias remain supported.

Each instance holds its own lock until it exits. A second launch of the same
instance fails promptly. Any occupied selected port also stops startup without
reusing or killing its listener. Stop the existing launch with Control-C before
restarting it, including an older launcher from before this isolation change.
Shutdown and failed startup stop only the process trees created by that launch.
State files record the instance, launch ID, ports, and owned process IDs without
credentials; they are not used as permission to stop arbitrary processes.

The launcher supplies matching backend and web tokens and permits only its web
and backend loopback origins. Named or custom-shell launches receive fresh
credentials. Default launches still accept explicit `GLOWBOM_SERVER_TOKEN`, its
legacy `GLOWBY_SERVER_TOKEN` alias, and `OPENCODE_SERVER_PASSWORD`. Credentials
are printed only when `--show-local-auth` is explicitly requested.
Inherited packaged-app paths, routing overrides, and `OPENCODE_URL` are cleared
so the selected local ports control the launch. Provider connections and coding
agent executable preferences stay available.

A compatible shell reads `GLOWBOM_WEB_PORT`, `VITE_BACKEND_TARGET`, and
`VITE_GLOWBOM_SERVER_TOKEN`, binds to `127.0.0.1`, and refuses automatic port
fallback. It serves `GET /__glowbom/launch` as JSON containing `instance` and
`launchId` from `GLOWBOM_INSTANCE` and `GLOWBOM_LAUNCH_ID`. These are public
process identity values, not authentication credentials. Do not return the
backend token from this endpoint. Readiness requires this exact identity from
the shell and backend `/healthz`; HTTP success by itself is insufficient.
A supervising launcher can supply a fresh `GLOWBOM_LAUNCH_ID` consisting of 32
lowercase hexadecimal characters to identify the process it started.

### Linux folder picker

You can paste a full folder path into the project picker. To choose a folder
in a graphical window, install `zenity`, `qarma`, `yad`, or `kdialog`.
`glowbom doctor` reports whether it found one.

To ask Glowbom to install Zenity on a Linux desktop, run:

```sh
glowbom start --install-folder-picker
```

Your package manager can ask for an administrator password for this optional
installation. The usual `glowbom start` command skips it.
Older Linux releases can offer to install Zenity at startup. Use the source
installer above for the current behavior.

## OpenCode versions

Glowbom detects the installed OpenCode version and chooses the matching server
arguments and API adapter. `glowbom doctor` shows the version, adapter, executable,
and version preference. From this directory, run `go run . doctor`.

Tools settings offers Automatic, OpenCode 1, and OpenCode 2. Automatic checks PATH
first, then common installation folders.
Restart Glowbom after changing the preference. Selecting a version requires that
version to be installed; Glowbom does not replace an installation.

For a particular executable, set `GLOWBOM_OPENCODE_BIN` to its path. Set
`GLOWBOM_OPENCODE_VERSION` to `auto`, `v1`, or `v2` to override the saved preference.
These settings apply to both `doctor` and backend startup. `OPENCODE_URL` uses the
configured server, whose API version is detected through its health endpoint.

The V2 adapter targets the native API checked with OpenCode 2.0.21. Automated
tests cover chat, model lists, session lifecycle, streaming, and replies. A real
provider generation still needs a manual check with the selected account.

## Optional Glowbom account

This source includes browser login, allowance reads, logout, hosted image generation, saved project downloads, a clean starter download, and combined project exports. A Glowbom account is not required for `doctor`, `start`, or `template`. Build from this source to try commands that may not yet be in your installed CLI release.

```sh
glowbom login
glowbom account
glowbom logout
```

Login opens the Glowbom sign-in page. Choose your account and approve the connection. The browser returns to a temporary localhost listener on this computer and shows **Build something great.** after the terminal saves the credentials. The listener closes when login finishes or expires. Account tokens never appear in browser URLs.

On a remote server, use `glowbom login --device-auth --no-browser` and open the printed link on another device. This mode asks you to enter the code from the terminal and uses polling instead of a localhost callback. Only approve a login you started. Both modes expire after five minutes.

`glowbom login --no-browser` alone still uses localhost: open its printed link in a browser on the same computer. Keep the login command running until it confirms the connection.

`glowbom account` displays your subscription category and remaining Glowbom credits. One dollar of generation allowance equals 200 credits, so a $20 allowance is 4,000 credits. Credentials refresh automatically when needed; use `glowbom account --refresh` to refresh immediately. `glowbom logout` removes the credentials from the selected store on this machine. Your browser and other machines remain signed in.

### Structured account status

`glowbom account --json` returns a versioned status for local applications, with
no tokens or dollar balances. Optional `remainingCredits` and `allowanceCredits`
fields report credits when the account service provides a balance. Missing values
mean unavailable, not zero. `--refresh` can be combined with `--json`.

```json
{"version":1,"status":"signed_in","uid":"example-user","email":"person@example.com","subscriptionStatus":"premium","remainingCredits":2500,"allowanceCredits":4000}
```

`status` is `signed_in`, `signed_out`, or `unavailable`. Signed-in responses include
the verified identity and hosted subscription category. A verified account whose
billing record is not ready returns `subscriptionStatus: "unknown"` and
`code: "account_not_ready"`. Missing credentials or a rejected session return
`signed_out`; credential-store and network failures return `unavailable`, without
identity fields. Exit status is zero for signed-in or signed-out results and one
for unavailable results. Check the JSON version and status before using the fields.

The optional [local account bridge](../backend/ACCOUNT.md) lets Glowbom Live start
browser login and read this status through the authenticated OSS backend.

## Download a clean starter

Start a new project without signing in:

```sh
glowbom template
glowbom template --output ~/Downloads/my-new-project
```

The default creates a unique `glowbom-template-*` folder in the current directory. `--output` names a new folder whose parent must already exist. Existing files, folders, and symlinks are never replaced.

This downloads the current public starter from [audio.glowbom.com/starter.zip](https://audio.glowbom.com/starter.zip), checks the ZIP, and extracts the Apple, Android, and web projects together with their manifest and instructions. Finder metadata is removed, and the Android Gradle launcher stays executable. No code is run and no dependencies are installed. Platform builds still need their development tools.

Each run fetches the shared URL, so a replacement starter is available without rebuilding the CLI. Cloudflare may still serve a cached copy after an upload; purge that URL's cache when publishing an immediate update. Compatible ZIPs must stay within 8 MiB downloaded, 16 MiB unpacked, and 512 archive entries. Downloaded files are checked for unsafe paths and ZIP checksum errors before extraction.

`template` gives you a clean starter. `pull` downloads your account's saved generation and exports. Use `export` to combine the two in a new project folder. All three commands preserve existing local work.

From this source directory, use `go run . template --output ~/Downloads/my-new-project`. Run `go run . template --help` for the options. The command requires no Firebase or Cloudflare deployment.

## Pull your saved project

Finish saving your project in Glowbom, then download it with your existing login:

```sh
glowbom pull
glowbom pull --output ~/Downloads/my-glowbom-project
```

The default creates a unique `glowbom-project-*` folder in the current directory. `--output` names a new folder whose parent must already exist. Any existing file, directory, or symlink at that destination is rejected, including an empty directory. Choose a new folder for each pull.

The command downloads the current saved project from your account, checks the ZIP, and extracts its files. It preserves `glowbom.json`, the prompt, the saved source exports, and any drawing or icon listed in that manifest. This is the saved generation bundle; it does not assemble a complete platform project or install dependencies. No downloaded code is run. Only files included in the saved manifest are extracted.

Pull is a manual download. It does not upload local edits or keep the folder synchronized. Save first and wait for the save to finish before pulling. The API currently limits the bundle to 100 files and 9 MiB of unpacked content. An unfinished or missing save produces a message without replacing local work.

From this source directory, run `go run . pull --output ~/Downloads/my-glowbom-project`. `go run . pull --help` shows the options. Pull uses the existing API endpoint and requires no server deployment. Automated tests use simulated project responses and credentials; a real account project download remains a manual check.

## Export a complete project folder

Finish saving your project in Glowbom, wait for the save to complete, and sign in to the CLI:

```sh
glowbom login
glowbom export
glowbom export --output ~/Downloads/my-exported-project
```

`export` downloads your current saved generation from the account API and the public [starter ZIP](https://audio.glowbom.com/starter.zip), then combines them into one folder. It includes the starter's Apple, Android, and web projects with your available generated code placed inside them. The original source exports, prompt, and any saved drawing or icon remain included.

| Saved output | Placement in the exported folder |
| --- | --- |
| Nonempty processed HTML, otherwise raw HTML | `prototype/index.html` |
| SwiftUI | `apple/Custom/AiExtensions.swift` |
| Kotlin | `android/app/src/main/java/com/glowbom/custom/AiExtensions.kt` |
| Next.js | `web/src/app/components/AiExtensions.tsx` |

A nonempty HTML prototype is required. Platforms without saved generated code keep their starter files. Export does not generate missing translations, execute downloaded code, install dependencies, or build an app. Open the resulting folder with your development tools or the local Glowbom OSS workflow to continue.

Without `--output`, the command creates a unique `glowbom-export-*` folder in the current directory. With `--output`, choose a new destination whose parent already exists. Existing files, directories, and symlinks are never replaced, including empty directories. This is a manual export, so later cloud changes and local edits are not synchronized.

Use `pull` when you only need the saved generation files, `template` for a clean starter without an account, and `export` for the combined platform folders. Both `pull` and `export` require login and use the saved cloud version; they cannot retrieve unsaved browser changes.

Build the updated CLI source before trying this new command, or run `go run . export --output ~/Downloads/my-exported-project` from this directory. `go run . export --help` shows the options. Export reuses the existing `GET /project` API and public starter URL, so it requires no Firebase Functions or Cloudflare Worker redeployment. The command is available in source; a packaged release remains pending.

### How export assembles the folder

1. Check the saved CLI login and the destination. Refresh the account token when needed, then request the saved generation ZIP from `GET /project`.
2. Validate that bundle, then download the public starter. The starter request receives no account token or cookies.
3. Combine both archives locally in memory. Read `glowbom.json` to find the saved files by format, keep the originals at their saved paths, and place copies in the platform locations above. Prefer nonempty processed HTML, falling back to raw HTML.
4. Prepare the platform copies: add `import SwiftUI`, the Kotlin `com.glowbom.custom` package, or the Next.js `"use client"` directive when missing. Change supported `enabled = false` declarations to `true`. Original exported source files stay unchanged.
5. Copy a saved icon to `icon.png`, `web/src/app/icon.png`, and `web/public/icon.png`. Merge the saved manifest with the starter's platform targets and set its prototype and instructions paths. Remove the starter's sample prototype assets and dates that were not supplied by the saved project.
6. Validate the combined paths and sizes, then write one new project folder. The command rejects unsafe or conflicting paths, preserves the Android Gradle launcher's executable permission, and cleans up its incomplete output on failure or cancellation.

The result is an extracted folder. It does not leave two ZIP downloads to combine by hand. Available generated code is installed, but each platform still needs its normal dependencies, configuration, and build checks.

### Implementation files

| File | Responsibility |
| --- | --- |
| [main.go](main.go) | Register `export` and show it in CLI help. |
| [export.go](export.go) | Parse options, coordinate login and downloads, assemble the project, and report the destination. |
| [export_archive.go](export_archive.go) | Place generated files, prepare platform copies, merge the manifest, and validate the combined archive entries. |
| [pull.go](pull.go) | Share the existing authenticated project download and token refresh behavior with `pull`. |
| [template.go](template.go) | Reuse the public starter download and ZIP validation. |
| [pull_archive.go](pull_archive.go) | Reuse saved-bundle validation and extraction that protects existing local files. |
| [export_test.go](export_test.go) and [export_archive_test.go](export_archive_test.go) | Check command behavior, authentication, cancellation, file placement, and invalid archives. |

The implementation adds `export.go`, `export_archive.go`, and their tests, and updates `main.go` and `pull.go`. It reuses `template.go` and `pull_archive.go` without changing them for this command. Tests use synthetic archives and local test servers, with no hosted account required.

## Generate an image

Sign in, then describe an image:

```sh
glowbom generate-image "A friendly robot watering a garden"
glowbom generate-image "A watercolor version of this character" --ref character.png --output watercolor.png
glowbom generate-image "Combine this character and setting" --ref character.png --ref garden.jpg --output ./assets/
```

The command uses your Glowbom account allowance and downloads the result to the current directory with a unique filename. `--output` selects a new filename or an existing directory. It does not overwrite existing files or create missing directories. The terminal prints the saved path and the generation cost returned by the API, or says when accounting is still pending.

Repeat `--ref` to supply multiple local image files or HTTPS image URLs. The CLI reads their contents and sends them with the prompt. Flux fast and Grok Imagine Image 2.0 accept up to five references. Flux high, Nano Banana 2, Nano Banana 2 Lite, and GPT Image 2.5 Flare accept up to eight. References must fit within the API's combined seven-million-character data limit. Flux also limits each reference to four megapixels, with a combined nine-megapixel limit for high quality.

```sh
glowbom generate-image "Match the colors and composition" --ref palette.png --ref layout.jpg --quality high
glowbom generate-image "An illustrated scene with these objects" --ref object.png --source nano-banana
glowbom generate-image "A friendly robot" --source nano-banana-2-lite
glowbom generate-image "A colorful garden" --source gpt-image-2.5-flare
glowbom generate-image "Paint this garden at dawn" --source grok-imagine-image-2.0 --ref garden.jpg
glowbom generate-image "A mountain landscape" --format webp --output mountains.webp
```

`--format` accepts `png`, `jpg`, or `webp` and defaults to PNG. Use the default format for Nano Banana 2 Lite, GPT Image 2.5 Flare, and Grok. These models return the provider's native image format. Automatically named files use the actual returned format, such as `.jpg` for JPEG. An explicit output filename is kept as given. Its extension does not convert the image. `--quality high` selects the higher-quality Flux reference model.

All models use your Glowbom account allowance. Glowbom supplies the provider key. The hosted service must support the selected model.

Nano Banana 2 Lite and GPT Image 2.5 Flare each use 16.08 Glowbom credits ($0.0804), including references. Grok Imagine Image 2.0 reserves 9.6 credits ($0.048) for one square 1K image at low quality, plus 2.4 credits ($0.012) per reference. The CLI shows that maximum before sending the request and reports the settled charge when available.

The CLI downloads each new image from a temporary provider link. A new generation can spend credits even if its download fails. If the connection drops, check your account before running the command again. Running it again starts a new paid request.

If an older CLI gave you an ElevenLabs request ID, use `--request-id` with the original prompt, model, and references to check it. An existing saved job can return a fresh link to the original image. A request with only a billing record can report its charge but cannot return the image. If the original request never reached the server, supplying its ID can start the first generation.

All models accept PNG, JPEG, and WebP references. Flux and Nano Banana 2 also accept GIF and can produce transparent backgrounds. Flux fast requires WebP files with an extended header that the API can measure. Use PNG, JPEG, or high quality when the CLI reports an unsupported WebP reference. Invalid local inputs and output paths are checked before generation. Generated downloads are limited to 25 MiB. Downloads never receive your account token.

From this source directory, use `go run . generate-image ...` in place of `glowbom generate-image ...`. Run `glowbom generate-image --help` for all options. Login, token refresh, account lookup, logout, and image generation with references using both Flux and Nano Banana passed user-run production smoke tests. The Grok and updated ElevenLabs paths still need live provider acceptance. Automated tests use simulated API and image servers without spending account allowance.

## Storage and configuration

Credentials use the system keyring by default. On headless macOS or Linux, explicitly set `GLOWBOM_CREDENTIAL_STORE=file` to use a private file instead. There is no automatic fallback. Use the same setting for login, account, and logout.

The file store uses the operating system's user configuration directory, under `glowbom/accounts`, with directory mode 0700 and file mode 0600. `GLOWBOM_CONFIG_DIR` can select a different absolute directory. The CLI rejects locations inside source checkouts, recognized project roots, or your current working folder, including paths that reach them through symlinks. It checks parent folders too, so running from a project subfolder does not bypass the rule. Home and the filesystem root are not treated as projects merely because you run the CLI there. Existing external credential files and the default keyring continue to work. Never share credential files.

Detection uses repository markers, Glowbom project records (`glowbom.json`, `.glowbom/studio.json`, `.glowbom/chat.json`, and `project-book/book.json`), the `backend/` plus `web/` source layout, and common language manifests such as `package.json`, `go.mod`, and `Cargo.toml`. A plain `.glowbom` user settings directory does not mark your home as a project. The CLI cannot identify unrelated, unmarked project folders automatically; choose a dedicated user configuration directory and keep it out of source archives.

If an old file-store location is rejected, choose a private directory outside your projects and run `glowbom login` again. Remove the old credential file separately and keep it out of source archives. The CLI does not move or copy rejected credentials.

`GLOWBOM_ACCOUNT_API_URL` and `GLOWBOM_LOGIN_URL` override the hosted API and browser sign-in addresses. Only use endpoints you trust: they receive your account credentials. HTTPS is required. For a local test server, set `GLOWBOM_AUTH_LOCAL=1` and set both addresses to HTTP loopback URLs. Credentials for different API addresses are stored separately.

## Build and test

From this directory:

```sh
go build -o glowbom .
go test ./...
```

Tests use local HTTP servers and temporary credential files. They do not access a hosted Glowbom account. Real keyring access and production browser providers need manual release testing.
