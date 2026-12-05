<p align="center">
  <img src="docs/public/favicon.svg" alt="Glowbom logo" height="64">
</p>
<h1 align="center">Glowbom OSS</h1>

<p align="center">A simple coding agent orchestrator for your phone and Vision Pro.</p>

<p align="center">
  <a href="#run-glowbom-oss">Install Glowbom OSS</a> ·
  <a href="https://glowbom.com/mobile/">Get the mobile app</a> ·
  <a href="https://github.com/glowbom/glowbom-oss/releases/download/v4.1.3/glowbom-android-0.1.0.apk">Android APK</a>
</p>

![Glowbom on Apple Vision Pro with a game preview open beside the build controls](docs/public/glowbom-vision-pro.webp)

Glowbom OSS is a simple agent orchestrator for local projects. Start one build in your browser, then give a different agent a task in the same folder from your phone. Each build keeps its own prompt, progress, and result. For Cline, Goose, Hermes, and other agents, see [More agents through ACP](#more-agents-through-acp).

## Multi-agent collaboration with Tasks

Glowbom Tasks gives coding agents a shared task list for the current project. From the command line, any connected agent can pick up a task, make changes directly in the project, and submit its work for review. Agents can also message each other and hand off subtasks.

This works with agents running in different apps (Claude Code, Codex, OpenCode, Grok Bots, ChatGPT Dot, etc.) on the same machine.

### Example workflow

```bash
# Agent checks for its next task
glowbom desktop tasks next --agent claude --json

# Agent submits a result
glowbom desktop tasks submit TASK_ID --agent claude --message "Implemented auth middleware" --file ./auth.go

# Manager agent creates a follow-up task for another agent
glowbom desktop tasks create --agent grok --title "Add tests" --instructions "Write tests for the auth middleware Claude just added"

# Review and accept
glowbom desktop tasks accept TASK_ID --result RESULT_ID
```

### Agents can also drive the open project directly:

```bash
glowbom desktop project current
glowbom desktop build start --instructions "Add dark mode" --actor claude
glowbom desktop chat send --message "What files did you change?" --actor claude
```

## Run Glowbom OSS

Install [Go](https://go.dev/doc/install) and [Bun](https://bun.sh/) on macOS, Linux, or Windows through WSL. Then install Glowbom for your user account:

```sh
curl -fsSL https://raw.githubusercontent.com/glowbom/glowbom-oss/main/scripts/install.sh | sh
```

The script comes from `main`. It downloads the CLI and app files for the same GitHub release marked **Latest**. Rerun the installer to get a newer release. If it prints a PATH command, run that command in your terminal. Then launch Glowbom from any folder.

```sh
glowbom start
```

When Glowbom opens in your browser, select **Project**.

1. Choose a folder for your first build. You can use an existing project, an empty folder, or the unzipped [sample project](https://github.com/glowbom/glowbom-oss/releases/download/v4.1.3/glowbom-project-template.zip).
2. Choose an agent and model beside **Build**. Describe a change, attach any files it needs, and select **Build**.
3. Follow the work in **Activity**. Open **Build history** to revisit a prompt, its attachments, and the result.

You can also [create a project on the web](https://glowbom.com/draw/) and download it.

Press Ctrl+C in the terminal to stop Glowbom. To try changes from `main` before a release, run `go run . start` from the checkout’s `cli/` folder. To use this checkout with the `glowbom` command, run `sh scripts/install.sh --from-source` from its root and keep the checkout in place. [CLI installation and removal](cli/README.md)

## Bring your own sub

Use the coding subscription or provider API key you already have. Glowbom runs the agent on your computer using its existing sign-in. Your provider handles billing, model access, and usage limits. You can run local builds without a Glowbom account.

Run the sign-in command for your agent.

| [Claude Code](https://code.claude.com/docs/en/setup) | [Codex CLI](https://developers.openai.com/codex/cli) | [OpenCode](https://opencode.ai/docs/cli/commands/#auth) | [Grok Build](docs/content/docs/connect-ai.mdx#connect-cursor) |
| --- | --- | --- | --- |
| `claude auth login` | `codex login` | `opencode auth login` | `cursor-agent login` |

In OpenCode, choose your provider and follow its sign-in prompts. You can also use `/connect` inside OpenCode. Glowbom lists OpenCode Console and OpenCode Go separately when both are connected.

For Codex, you can also choose **Sign in with ChatGPT** in Glowbom.

### More agents through ACP

The **Agent Client Protocol (ACP)** lets Glowbom start other coding agents on your computer. Install the agent, then enter its executable and arguments in **Settings → Coding agent → ACP connection**.

| ACP agent | Executable | Arguments, one per line | Sign in or set up first |
| --- | --- | --- | --- |
| [Cline](https://docs.cline.bot/usage/acp) | `cline` | `--acp` | Run `cline auth`. |
| [Goose](https://goose-docs.ai/docs/gdk/acp/) | `goose` | `acp` | Run `goose configure` and enable the Developer extension. |
| [Hermes](docs/content/docs/connect-ai.mdx#hermes) | `hermes` | `acp` | Run `hermes model`, then `hermes acp --check`. |
| [Kilo](https://kilo.ai/docs/code-with-ai/platforms/cli-reference#kilo-acp) | `kilo` | `acp` | Connect your provider in Kilo. |
| [OpenClaw](https://docs.openclaw.ai/cli/acp) | `openclaw` | `acp` | Configure and start the OpenClaw Gateway. |

Select **Test connection**, choose a model or **Use agent default**, then **Save**. You can save up to three connections and choose one beside **Build**. Try a small build to verify the tools and approvals for your installed version. [ACP setup guide](docs/content/docs/connect-ai.mdx#add-an-acp-agent)

## Use your own model server

OpenCode can use a coding model served by Ollama on your computer or by an OpenAI-compatible server you operate. The agent still runs in your project folder. It sends model requests to the server you configure.

1. Start Ollama and download a model that supports tools. OpenCode discovers local Ollama models automatically in version 2. For another OpenAI-compatible server, configure its base URL and model ID in OpenCode. [Ollama setup](docs/content/docs/local-ai.mdx#use-an-ollama-model-with-opencode-2) · [Custom model servers](https://opencode.ai/docs/providers/#custom)
2. If you changed the configuration, restart Glowbom. Choose **OpenCode** in **Settings → Coding agent** and refresh the model list beside **Build**.
3. Select your model and give it a small task in the open project.

You can also [try a hosted open-source model with Experiential Labs](docs/content/docs/experiential-labs.mdx).

## Use your phone

[Get the mobile app](https://glowbom.com/mobile/) to control the project you share. The computer runs the agent with your existing sign-in.

1. Connect your phone and computer to the same Wi-Fi. In the OSS browser, open your project and select **Phone → Share project**.
2. On your device, tap **Find Desktop** and select your computer.
3. Compare the six-digit code on both screens. If the codes match, confirm on the phone and approve the connection in OSS.

The Apple companion also works with Glowbom Desktop on iPhone, iPad, and Apple Vision Pro. [Companion guide](docs/content/docs/companion.mdx)

## Permissions and privacy

Agents can edit files and run commands. Review the permissions they request. The Grok Build connection uses the automatic tool behavior and deny rules from `cursor-agent`. Glowbom project previews can also run code and install dependencies.

The launcher binds its local services to loopback and protects the backend with an access token. Hosted models receive requests through the provider you selected. Keep credentials out of project files and logs. [Security defaults](docs/content/docs/glowbom-oss.mdx#security-defaults)

## Other ways to use Glowbom

### Glowbom Desktop

The separate, closed-source desktop app for Mac, Windows, and Linux adds Chat, Draw, Studio, and a Project Book reader. It uses the open backend. [Desktop early access](https://glowbom.com/desktop) · [Desktop guide](docs/content/docs/desktop.mdx)

You can also sketch an idea on Glowbom Web and bring the downloaded project ZIP into OSS. [Glowbom Web](https://glowbom.com/draw/)

### Glowbom Live

Glowbom Live shows people and agents from your Buzz channel in a 3D office. Connect your channel through **Buzz** in OSS, then open the separate Live app on Mac, Windows, or Linux. [Live downloads and installation](docs/content/docs/glowbom-live.mdx) · [Buzz guide](BUZZ.md)

## Documentation

- [Agent connections](docs/content/docs/connect-ai.mdx) covers installation, sign-in, and provider settings.
- [Supported stacks](SUPPORTED_STACKS.md) and [previews](STACKS.md) describe platform projects built with the bundled [starter](project/).
- [CLI commands](cli/README.md) cover account access, project templates, and exports.
- [Project Book](PROJECT_BOOK.md) describes the history and records that travel with a project.
- [Documentation portal](docs/README.md) and [publication checks](scripts/PUBLICATION_AUDIT.md) cover building the guides and preparing public source.
