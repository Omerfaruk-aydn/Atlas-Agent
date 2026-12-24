# Atlas Agent guides

Everything that used to live in one long README, split by topic. Start with the
[README](../../README.md) if you are new; come here when you need the details.

[Back to the README](../../README.md)

## Start here

| Guide | What it covers |
| --- | --- |
| [Overview](overview.md) | What Atlas Agent is, and an honest comparison with other coding agents |
| [Install and first session](install.md) | Every install method, upgrading, and a first session worth running |
| [Feature tour](features.md) | All eighteen features, each with a clip recorded on a real model |
| [Benchmarks](benchmarks.md) | Startup, install size, same-model comparisons, and how to reproduce them |

## Using it

| Guide | What it covers |
| --- | --- |
| [CLI reference](cli.md) | Every `atlas-agent` subcommand and in-session command |
| [Agents, delegation and goals](delegation.md) | `agent`, `orchestrate`, `delegate`, `debate`, `/goal`, subagent modes, configuring by chat |
| [Tools](tools.md) | The built-in tools, grouped by what they are for |
| [Providers and models](providers.md) | API keys, coding-plan sign-ins, local models, model roles and fallbacks |
| [Context and cost](cost.md) | Why delegation is cheaper, and the controls that bound the bill |
| [Permissions and safety](safety.md) | What asks first, what is refused, and how to change it |
| [Sessions, worktrees and teams](sessions.md) | Parallel work without collisions |
| [Living specifications](../living-specs.md) | Durable specs: requirements, decisions, review, approval, evidence-gated verification, drift and plan traceability |
| [Daemon and background jobs](../daemon.md) | Durable multi-project job supervisor: priorities, leases, budgets, recovery, CLI and control API |

## Making it yours

| Guide | What it covers |
| --- | --- |
| [Skills, MCP and hooks](extending.md) | Skills, MCP servers, hooks and context files |
| [Configuration](configuration.md) | Where config lives and the options people change most |
| [Recipes and prompting](recipes.md) | Ready-made workflows for common jobs, and how to ask for work |

## The project

| Guide | What it covers |
| --- | --- |
| [Architecture and development](architecture.md) | How the code is organised, building and testing |
| [Troubleshooting, FAQ and known gaps](troubleshooting.md) | Fixes, common questions, and where help is most useful |
| [Hooks protocol](../hooks/README.md) | The full hook input and output contract |
| [Agent platform](../AGENT_PLATFORM.md) | Credential vault, scheduled agents, task board, tool pipelines, source memory |
| [Prompt system](../PROMPT_SYSTEM.md) | Prompt composition, role policy and matched evaluation |
