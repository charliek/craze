"""Plan 059: `craze skill` CLI contract and native `~/.agents/skills` discovery."""

from __future__ import annotations

import json
import os
import subprocess
from pathlib import Path

import pytest

from sse_fixture import SSEFixture, write_native_config


@pytest.fixture
def fixture_server():
    server = SSEFixture().start()
    try:
        yield server
    finally:
        server.close()


def _run_craze(
    craze_bin: Path, *args: str, cwd: Path | None = None, timeout: float = 15
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [str(craze_bin), *args],
        cwd=str(cwd) if cwd is not None else None,
        check=False,
        capture_output=True,
        text=True,
        env=os.environ.copy(),
        timeout=timeout,
    )


def _system_text(request) -> str:
    for msg in request.messages:
        if msg.get("role") != "system":
            continue
        content = msg.get("content", "")
        if isinstance(content, str):
            return content
        if isinstance(content, list):
            return "".join(p.get("text", "") for p in content if isinstance(p, dict))
    raise AssertionError(f"no system message in {request.messages}")


def test_skill_help_and_unknown_subcommand_contract(craze_bin: Path) -> None:
    proc = _run_craze(craze_bin, "skill")
    assert proc.returncode == 0, proc.stderr
    assert "install" in proc.stdout

    secret = "sk-secret-skill-subcmd"
    bad = _run_craze(craze_bin, "skill", secret)
    assert bad.returncode == 2
    assert secret not in bad.stderr
    assert secret not in bad.stdout

    conflict = _run_craze(craze_bin, "skill", "install", "--claude", "--no-claude", "--json")
    assert conflict.returncode == 2
    body = json.loads(conflict.stdout)
    assert body["error"]["kind"] == "usage"


def test_skill_status_and_uninstall(craze_bin: Path) -> None:
    home = Path(os.environ["HOME"])
    canon = home / ".agents" / "skills" / "craze"

    def skill(*args: str) -> dict:
        proc = _run_craze(craze_bin, "skill", *args, "--json")
        assert proc.returncode == 0, proc.stderr
        return json.loads(proc.stdout)

    assert skill("status")["skills"][0]["state"] == "missing"
    skill("install")
    report = skill("status")
    entry = report["skills"][0]
    assert (entry["state"], entry["edited"], entry["outdated"]) == ("managed", False, False)
    assert report["update"] == ["craze", "skill", "install"]

    (canon / "SKILL.md").write_text("mine")
    assert skill("status")["skills"][0]["edited"] is True
    refused = _run_craze(craze_bin, "skill", "uninstall")
    assert refused.returncode == 1
    assert "--force" in refused.stderr
    assert (canon / "SKILL.md").read_text() == "mine"

    assert skill("uninstall", "--force")["skills"][0]["status"] == "removed"
    assert not canon.exists()
    assert not (home / ".claude" / "skills" / "craze").is_symlink()
    assert skill("uninstall")["skills"][0]["status"] == "absent"


def test_skill_install_user_default_idempotency_and_symlink(craze_bin: Path) -> None:
    home = Path(os.environ["HOME"])

    first = _run_craze(craze_bin, "skill", "install", "--json")
    assert first.returncode == 0, first.stderr
    res1 = json.loads(first.stdout)
    canon = home / ".agents" / "skills" / "craze"
    link = home / ".claude" / "skills" / "craze"

    assert res1["skill"] == "craze"
    assert res1["scope"] == "user"
    assert res1["status"] == "installed"
    assert Path(res1["dir"]) == canon
    assert Path(res1["link"]) == link
    assert "SKILL.md" in res1["files"]
    assert (canon / "SKILL.md").is_file()
    assert link.is_symlink()
    assert not Path(os.readlink(link)).is_absolute()
    assert res1["target"] == os.readlink(link)
    assert link.resolve() == canon.resolve()

    second = _run_craze(craze_bin, "skill", "install", "--json")
    assert second.returncode == 0, second.stderr
    res2 = json.loads(second.stdout)
    assert res2["status"] == "unchanged"


def test_skill_install_project_flags_and_force_conflict(craze_bin: Path, tmp_path: Path) -> None:
    proj = tmp_path / "repo"
    proj.mkdir()

    # Default --project writes ./.agents/skills/craze only (no ./.claude/skills/craze).
    p1 = _run_craze(craze_bin, "skill", "install", "--project", "--json", cwd=proj)
    assert p1.returncode == 0, p1.stderr
    r1 = json.loads(p1.stdout)
    assert r1["scope"] == "project"
    assert r1["status"] == "installed"
    assert "link" not in r1
    assert (proj / ".agents" / "skills" / "craze" / "SKILL.md").is_file()
    assert not (proj / ".claude" / "skills" / "craze").exists()

    # Opt-in --project --claude adds ./.claude/skills/craze symlink.
    p2 = _run_craze(craze_bin, "skill", "install", "--project", "--claude", "--json", cwd=proj)
    assert p2.returncode == 0, p2.stderr
    r2 = json.loads(p2.stdout)
    proj_link = proj / ".claude" / "skills" / "craze"
    assert Path(r2["link"]) == proj_link
    assert proj_link.is_symlink()
    assert proj_link.resolve() == (proj / ".agents" / "skills" / "craze").resolve()

    # Unmanaged real dir at ~/.claude/skills/craze is refused without --force (exit 1 + JSON error)
    # and replaced with --force.
    home = Path(os.environ["HOME"])
    unmanaged = home / ".claude" / "skills" / "craze"
    unmanaged.mkdir(parents=True)
    (unmanaged / "SKILL.md").write_text("custom", encoding="utf-8")

    refused = _run_craze(craze_bin, "skill", "install", "--json")
    assert refused.returncode == 1
    err_body = json.loads(refused.stdout)
    assert err_body["error"]["kind"] == "internal"
    assert "--force" in err_body["error"]["message"]
    assert (unmanaged / "SKILL.md").read_text(encoding="utf-8") == "custom"

    forced = _run_craze(craze_bin, "skill", "install", "--force", "--json")
    assert forced.returncode == 0, forced.stderr
    assert unmanaged.is_symlink()


def test_skill_install_plugin_overlap_note(craze_bin: Path) -> None:
    home = Path(os.environ["HOME"])
    claude_dir = home / ".claude"
    claude_dir.mkdir(parents=True, exist_ok=True)
    (claude_dir / "settings.json").write_text(
        json.dumps({"enabledPlugins": {"craze@craze": True}}), encoding="utf-8"
    )

    proc = _run_craze(craze_bin, "skill", "install")
    assert proc.returncode == 0, proc.stderr
    assert "--no-claude" in proc.stderr

    proc_json = _run_craze(craze_bin, "skill", "install", "--json")
    assert proc_json.returncode == 0, proc_json.stderr
    res = json.loads(proc_json.stdout)
    assert "--no-claude" in res.get("note", "")


@pytest.mark.parametrize("extra_args", [(), ("--no-claude",)])
def test_skill_install_discovered_once_by_native_session(
    craze_bin: Path,
    tmp_path: Path,
    fixture_server: SSEFixture,
    extra_args: tuple[str, ...],
) -> None:
    """End-to-end round-trip: `craze skill install` (both default symlinked
    and `--no-claude`) makes `craze` discoverable exactly once in the native
    system prompt catalog, pointing at the canonical `~/.agents/skills/craze/SKILL.md`."""
    home = Path(os.environ["HOME"])
    install = _run_craze(craze_bin, "skill", "install", *extra_args, "--json")
    assert install.returncode == 0, install.stderr
    canon_skill_md = (home / ".agents" / "skills" / "craze" / "SKILL.md").resolve()
    assert canon_skill_md.is_file()

    if "--no-claude" in extra_args:
        assert not (home / ".claude" / "skills" / "craze").exists()
    else:
        assert (home / ".claude" / "skills" / "craze").is_symlink()

    ws = tmp_path / "ws"
    (ws / ".git").mkdir(parents=True)
    craze_home = Path(os.environ["CRAZE_HOME"])
    write_native_config(craze_home / "native", fixture_server.base_url)
    fixture_server.set_ok(text_parts=["ok"])

    env = os.environ.copy()
    env.pop("CRAZE_PROVIDER", None)
    env.pop("CRAZE_AGENT_BIN", None)
    proc = subprocess.run(
        [str(craze_bin), "prompt", "--json", "--provider", "native", "--workspace", str(ws), "hi"],
        check=False,
        capture_output=True,
        text=True,
        env=env,
        timeout=15,
    )
    assert proc.returncode == 0, proc.stdout + proc.stderr
    assert len(fixture_server.requests) == 1

    sent = _system_text(fixture_server.requests[0])
    assert "# Skills and commands" in sent, sent
    assert sent.count("- craze (skill)") == 1, sent
    assert f"  Path: {canon_skill_md}" in sent, sent


def _write_skill(root: Path, name: str, *extra: str) -> None:
    (root / name).mkdir(parents=True)
    front = "\n".join([f"name: {name}", f"description: about {name}", *extra])
    (root / name / "SKILL.md").write_text(f"---\n{front}\n---\n\nBODY-OF-{name}\n", encoding="utf-8")


def test_skill_overrides_reach_the_prompt_the_model_is_sent(
    craze_bin: Path, tmp_path: Path, fixture_server: SSEFixture
) -> None:
    """[skills.overrides] end to end: what is off or manual is not in the
    system prompt, a manual skill still runs when it is typed, and typing one
    that is off sends the text alone and says so."""
    fixture_server.set_ok(text_parts=["ok"])
    craze_home = Path(os.environ["CRAZE_HOME"])
    write_native_config(craze_home / "native", fixture_server.base_url)
    (craze_home / "config.toml").write_text(
        '[skills.overrides]\nbyhand = "manual"\ngone = "off"\nodd = "no"\n', encoding="utf-8"
    )
    ws = tmp_path / "ws"
    for name in ("kept", "byhand", "gone", "odd"):
        _write_skill(ws / ".agents" / "skills", name)
    _write_skill(ws / ".claude" / "skills", "claudes")

    proc = _run_craze(
        craze_bin, "prompt", "--json", "--provider", "native", "--workspace", str(ws),
        "/byhand\n/gone",
    )
    assert proc.returncode == 0, proc.stderr
    assert 'skills.overrides."odd" is not' in proc.stderr
    sent = fixture_server.requests[0]
    system = _system_text(sent)
    for name, listed in (("kept", True), ("odd", True), ("byhand", False), ("gone", False), ("claudes", False)):
        assert (f"- {name} (skill)" in system) is listed, name
    wire = json.dumps(sent.messages)
    assert "BODY-OF-byhand" in wire
    assert "BODY-OF-gone" not in wire
    events = [json.loads(line) for line in proc.stdout.splitlines() if line.strip()]
    notices = [e for e in events if e["type"] == "notice"]
    assert [n["title"] for n in notices] == ["/gone is turned off"]
    assert "craze skill set gone auto" in notices[0]["description"]

    plain = _run_craze(craze_bin, "prompt", "--provider", "native", "--workspace", str(ws), "/gone")
    assert plain.returncode == 0, plain.stderr
    assert "craze: /gone is turned off: " in plain.stderr
    assert "turned off" not in plain.stdout


def test_skill_list_reports_folders_states_and_what_was_passed_over(
    craze_bin: Path, tmp_path: Path
) -> None:
    """`craze skill list --json`: the contract a tool that manages the folders
    reads, with a file changed by nothing."""
    home, craze_home = Path(os.environ["HOME"]), Path(os.environ["CRAZE_HOME"])
    ws = tmp_path / "ws"
    (ws / ".git").mkdir(parents=True)
    _write_skill(ws / ".agents" / "skills", "deploy")
    _write_skill(home / ".agents" / "skills", "deploy")
    _write_skill(home / ".agents" / "skills", "pdf")
    _write_skill(craze_home / "skills", "pdf")
    _write_skill(craze_home / "skills", "shy", "disable-model-invocation: true")
    _write_skill(home / ".claude" / "skills", "claudes")
    craze_home.mkdir(exist_ok=True)
    config = craze_home / "config.toml"
    config.write_text('[skills.overrides]\n"user:deploy" = "off"\npdf = "manual"\nnope = "off"\nodd = 1\n', encoding="utf-8")
    before = config.read_bytes()

    proc = _run_craze(craze_bin, "skill", "list", "-C", str(ws), "--json")
    assert proc.returncode == 0, proc.stderr
    assert proc.stderr == ""
    got = json.loads(proc.stdout)
    assert config.read_bytes() == before
    assert (got["schema"], got["provider"], got["workspace"]) == (1, "native", str(ws))
    assert got["config"]["path"] == str(config)
    assert got["config"]["disabled"] == []
    assert len(got["config"]["problems"]) == 1

    folders = [(f["kind"], f["source"], f["store"], f["status"], f["path"]) for f in got["folders"]]
    assert folders == [
        ("commands", "project", "claude", "missing", str(ws / ".claude" / "commands")),
        ("skills", "project", "craze", "missing", str(ws / ".craze" / "skills")),
        ("skills", "project", "agents", "read", str(ws / ".agents" / "skills")),
        ("commands", "user", "claude", "missing", str(home / ".claude" / "commands")),
        ("skills", "user", "craze", "read", str(craze_home / "skills")),
        ("skills", "user", "agents", "read", str(home / ".agents" / "skills")),
    ]
    skills = {s["id"]: s for s in got["skills"]}
    assert {i: (s["state"], s.get("command"), s.get("decidedBy"), s["listed"]) for i, s in skills.items()} == {
        "project:deploy": ("auto", "/project:deploy", None, True),
        "user:deploy": ("off", None, {"by": "config", "key": "user:deploy"}, False),
        "user:pdf": ("manual", "/pdf", {"by": "config", "key": "pdf"}, False),
        "user:shy": ("manual", "/shy", {"by": "skill", "key": "disable-model-invocation"}, False),
    }
    assert {s["folder"] for s in got["skills"]} <= {f["path"] for f in got["folders"]}
    assert got["skipped"] == [{
        "path": str(home / ".agents" / "skills" / "pdf" / "SKILL.md"),
        "folder": str(home / ".agents" / "skills"),
        "reason": "shadowed",
        "by": str(craze_home / "skills" / "pdf" / "SKILL.md"),
    }]
    assert got["notRead"] == [str(home / ".claude" / "skills" / "claudes" / "SKILL.md")]
    assert got["unmatched"] == ["nope"]

    words = _run_craze(craze_bin, "skill", "list", "-C", str(ws))
    assert words.returncode == 0, words.stderr
    for want in ("manual", "/pdf", "config.toml: pdf", "(not there)", "~/.claude/skills/claudes", "nope"):
        assert want in words.stdout, want

    missing = _run_craze(craze_bin, "skill", "list", "-C", str(tmp_path / "nowhere"))
    assert missing.returncode == 2


def test_skill_list_is_empty_lists_and_not_null(craze_bin: Path, tmp_path: Path) -> None:
    proc = _run_craze(craze_bin, "skill", "list", "-C", str(tmp_path), "--json")
    assert proc.returncode == 0, proc.stderr
    got = json.loads(proc.stdout)
    for key in ("skills", "skipped", "notRead", "unmatched", "notes"):
        assert got[key] == [], key
    assert got["config"]["disabled"] == [] and got["config"]["problems"] == []


def test_skill_set_changes_one_line_and_says_what_it_covers(craze_bin: Path, tmp_path: Path) -> None:
    craze_home = Path(os.environ["CRAZE_HOME"])
    config = craze_home / "config.toml"
    ws = tmp_path / "ws"
    _write_skill(ws / ".agents" / "skills", "deploy")
    _write_skill(craze_home / "skills", "deploy")
    _write_skill(craze_home / "skills", "shy", "disable-model-invocation: true")
    text = '# mine\ntheme = "nord"  # nice\n'
    config.write_text(text, encoding="utf-8")

    def set_(*args: str) -> dict:
        proc = _run_craze(craze_bin, "skill", "set", *args, "-C", str(ws), "--json")
        assert proc.returncode == 0, proc.stderr
        return json.loads(proc.stdout)

    dry = set_("deploy", "off", "--dry-run")
    assert (dry["changed"], dry["dryRun"], dry["config"]) == (True, True, str(config))
    assert dry["matches"] == [{"id": "project:deploy", "state": "off"}, {"id": "user:deploy", "state": "off"}]
    assert config.read_text(encoding="utf-8") == text

    assert "previous" not in set_("deploy", "off")
    assert config.read_text(encoding="utf-8") == text + '\n[skills.overrides]\ndeploy = "off"\n'
    kept = set_("project:deploy", "auto")
    assert kept["matches"] == [{"id": "project:deploy", "state": "auto"}]
    again = set_("deploy", "manual")
    assert again["previous"] == "off"
    assert again["matches"] == [{"id": "project:deploy", "state": "auto"}, {"id": "user:deploy", "state": "manual"}]
    assert ["project:deploy stays auto" in n for n in again["notes"]] == [True]
    assert set_("deploy", "manual")["changed"] is False
    assert "its own file" in set_("shy", "auto")["notes"][0]
    assert "no skill of that name" in set_("nope", "off")["notes"][0]

    words = _run_craze(craze_bin, "skill", "set", "/nope", "auto", "-C", str(ws))
    assert words.returncode == 0, words.stderr
    assert words.stdout == "nope is auto in new sessions (was off)\n"
    assert config.read_text(encoding="utf-8") == (
        text + '\n[skills.overrides]\ndeploy = "manual"\n"project:deploy" = "auto"\n'
    )


@pytest.mark.parametrize("args", [(), ("deploy",), ("deploy", "on"), ("a b", "off"), ("a:b:c", "off")])
def test_skill_set_usage_errors(craze_bin: Path, args: tuple[str, ...]) -> None:
    proc = _run_craze(craze_bin, "skill", "set", *args)
    assert proc.returncode == 2, proc.stdout + proc.stderr
    assert not (Path(os.environ["CRAZE_HOME"]) / "config.toml").exists()


def test_skill_set_refuses_a_file_it_cannot_edit(craze_bin: Path) -> None:
    config = Path(os.environ["CRAZE_HOME"]) / "config.toml"
    config.parent.mkdir(parents=True, exist_ok=True)
    for text in ("nope = = 1\n", '[skills]\noverrides = { a = "off" }\n'):
        config.write_text(text, encoding="utf-8")
        proc = _run_craze(craze_bin, "skill", "set", "b", "off", "--json")
        assert proc.returncode == 1
        assert json.loads(proc.stdout)["error"]["message"].startswith("craze skill set: ")
        assert config.read_text(encoding="utf-8") == text


def test_skill_set_wants_a_plugins_skill_by_its_full_name(craze_bin: Path, tmp_path: Path) -> None:
    """A plugin's skill is typed bare and set by its full name, so the bare one
    is refused with the name to use rather than saved to do nothing."""
    home = Path(os.environ["HOME"])
    root = tmp_path / "plugin"
    _write_skill(root / "skills", "watch")
    _write_skill(home / ".agents" / "skills", "hidden", "user-invocable: false")
    plugins = home / ".claude" / "plugins"
    plugins.mkdir(parents=True)
    (plugins / "installed_plugins.json").write_text(json.dumps({
        "version": 2, "plugins": {"pack@mkt": [{"scope": "user", "installPath": str(root)}]},
    }), encoding="utf-8")
    (home / ".claude" / "settings.json").write_text('{"enabledPlugins": {"pack@mkt": true}}', encoding="utf-8")

    got = json.loads(_run_craze(craze_bin, "skill", "list", "-C", str(tmp_path), "--json").stdout)
    watch = next(s for s in got["skills"] if s["name"] == "watch")
    assert (watch["id"], watch["command"], watch["folder"]) == ("pack:watch", "/watch", str(root))
    assert {"path": str(root), "kind": "plugin", "source": "pack", "store": "claude", "status": "read"} in got["folders"]

    bare = _run_craze(craze_bin, "skill", "set", "watch", "off", "-C", str(tmp_path))
    assert bare.returncode == 2
    assert "pack:watch" in bare.stderr
    full = _run_craze(craze_bin, "skill", "set", "pack:watch", "off", "-C", str(tmp_path), "--json")
    assert json.loads(full.stdout)["matches"] == [{"id": "pack:watch", "state": "off"}]

    hidden = _run_craze(craze_bin, "skill", "set", "hidden", "manual", "-C", str(tmp_path))
    assert hidden.returncode == 0
    assert "user:hidden comes to off" in hidden.stderr

    _run_craze(craze_bin, "skill", "set", "hidden", "off", "-C", str(tmp_path))
    was = _run_craze(craze_bin, "skill", "set", "user:hidden", "auto", "-C", str(tmp_path))
    assert was.stdout == "user:hidden is auto in new sessions (was off)\n"
