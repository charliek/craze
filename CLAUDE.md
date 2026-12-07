# CLAUDE.md

Working conventions for agent sessions in this repo.

## What this is

craze is a Linux and macOS TUI that drives coding agents: `grok` (the default; its unified build also runs Cursor's
models), Claude Code and `agy` over ACP (Agent Client Protocol), `codex app-server`, and craze's own native harness. It is
a proof of concept. Multi-project harness integration is later work.

## Per-commit gate

Run before every commit:

```shell
make lint && make test && make test-race && make build
```

Once `tests/cli/pyproject.toml` exists, also run `make test-cli` (and CI will).
Do not pipe gate commands through `| tail`.

CI runs `test` and `cli` on both `ubuntu-latest` and `macos-latest`; `lint`,
`build`, and `release-snapshot` stay ubuntu-only (see the comment atop
`.github/workflows/ci.yml` for why that split is safe). The mac-mini is the
live-smoke box for macOS: real `grok` (and other agent) sessions driven in tmux,
outside CI. Toolchain is [mise](https://mise.jdx.dev/) (`.mise.toml`); the
Makefile prepends `~/.local/share/mise/shims` so `make` works without an
activated shell.

## Verification beyond the gate

`scripts/verify/` holds the reviewed helpers plans run on a **committed** sha (exported to a short scratch
path, never the working tree): `gate.sh` (the gate; a concurrent run waits on golangci-lint's lock),
`cpu1.sh`, `starve.sh` (a CPU quota), `contend.sh` (copies sharing a few cores), `v1.sh` (the race soak:
`--plan`, then one `--job` per background command, then `--summary`), `v2.sh` (`craze prompt` parity against
commit `6581e0a`) and `v8.sh` (goldens, wire fixtures and schema files changed against the merge base). Each
prints its usage with `--help` and ends with a `<NAME>_EXIT=` line; output goes to
`~/.cache/craze-verify/<label>/`; `selftest.sh` checks their failure paths. A failure is diagnosed, never
re-run. For live smokes (the real grok, claude or native in a dedicated tmux server, or on the
mac-mini) follow the `craze-live-smoke` skill in `.claude/skills/`.

## Docs

**Docs change with the code.** A commit that changes user-visible behaviour (a command, flag, output, exit code,
key, slash command, config key, file, protocol member) updates `docs/reference/` in the same commit, plus the
overview pages (`docs/index.md`, `docs/getting-started/`, and a highlight line in the README) when it is a
headline feature, and `docs/getting-started/upgrading.md` when an existing behaviour changes. The README is a
quick overview for a reader: what craze is, highlights, install, a short quick start, the docs index. Detail
(keys, flags, cards, configuration) lives in `docs/` and the README links to it, never copies it. Drift tests in
`make test` enforce the reference pages' coverage: every visible command and its visible flags in `cli.md`
(`internal/cli/docs_test.go`; hidden commands and flags, deprecated flags and cobra's own `help`/`completion` are
exempt), every built-in slash command in `tui.md` and every `config.toml` key in `configuration.md`
(`internal/tui/docs_test.go`), every protocol method, notification, error code (string and JSON-RPC integer) and
reason in `protocol.md` (`internal/protocol/docs_test.go`). They check presence, not accuracy: describe the change,
don't just mention it.

Building the docs site is **not** in the per-commit gate. Run this only when touching `docs/`,
`zensical.toml`, `pyproject.toml`, `uv.lock`, or the docs workflows:

```shell
make docs
```

That is `uv sync --locked --group docs && uv run --locked zensical build --strict`.
Preview with `make docs-serve` (binds `0.0.0.0:7070`).

Gotchas:

1. Zensical **silently ignores unknown config keys** even under `--strict`.
2. Emoji callables must be `zensical.extensions.emoji.*`, not `material.extensions.emoji.*`.

## Evaluation (`eval/`)

`eval/` is the native harness's evaluation (a Python uv project, `crazeeval`); it is not
part of CI or the per-commit gate, and it spends real API money. The procedure is
`eval/RUNBOOK.md` (start with its §0 checklist); the reference is `eval/README.md`. Each
campaign's rollup is committed under `eval/results/<campaign>/` (`README.md` +
`summary.json`); the full archives live in the private repo `charliek/craze-evals`. Raw
runs stay local and are never uploaded.

## Plans

Panel-reviewed plans live outside this repo and are not committed.
