from __future__ import annotations

import json
import os
import shlex
import subprocess
import sys
from pathlib import Path

import pytest


def configure(work: Path, fake: Path, codex_script: str) -> None:
    subprocess.run(["git", "init", "--quiet", work], check=True)
    home = Path(os.environ["CRAZE_HOME"])
    home.mkdir(parents=True, exist_ok=True)
    wrapper = home / "fake-codex"
    wrapper.write_text(f"#!/bin/sh\nexec {shlex.quote(str(fake))} -script {codex_script} \"$@\"\n")
    wrapper.chmod(0o700)
    (home / "config.toml").write_text(
        f'[agents]\ncodex = "{wrapper}"\ngrok = "{fake}"\n'
        '[targets.test]\nmaker = "test"\neffort = "low"\n'
        '[[targets.test.routes]]\nprovider = "codex"\nmodel = "gpt-6.2-sol"\nbilling = "subscription"\n'
        '[[targets.test.routes]]\nprovider = "grok"\nmodel = "kimi-k3"\nbilling = "subscription"\n'
    )


def review(binary: Path, work: Path, *args: str, env: dict[str, str] | None = None):
    process = subprocess.run(
        [str(binary), "review", "-C", str(work), "--json", *args],
        env={**os.environ, "CRAZE_FAKE_SCRIPT": "echo", "CODEX_API_KEY": "", **(env or {})},
        stdin=subprocess.DEVNULL, capture_output=True, timeout=60,
    )
    return process, json.loads(process.stdout)


@pytest.mark.parametrize("script,code,kind,count", [
    ("codex-quota", 0, "quota", 2),
    ("codex-subscription-refused", 0, "auth", 2),
    ("codex-dirty-quota", 3, "quota", 1),
    ("codex-ask-freetext", 4, None, 1),
])
def test_real_host_fallback(craze_bin, fake_agent_bin, tmp_path, script, code, kind, count):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, script)
    proc, doc = review(craze_bin, work, "--target", "test", "--allow-same-provider", "review")
    assert proc.returncode == code, (proc.stderr, doc)
    assert len(doc["attempts"]) == count, doc
    if kind:
        assert doc["attempts"][0]["kind"] == kind, doc
    if code == 0:
        assert doc["route"]["provider"] == "grok" and doc["message"], doc
    if script == "codex-dirty-quota":
        assert doc["error"]["kind"] == "dirty_tree" and doc["dirtyFiles"], doc


def test_direct_paid_and_self_guard(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-apikey")
    args = ["--provider", "codex", "--allow-same-provider", "inspect"]
    env = {"CODEX_API_KEY": "test-key"}
    proc, doc = review(craze_bin, work, *args, env=env)
    assert proc.returncode == 1 and doc["error"]["kind"] == "config", doc
    proc, doc = review(craze_bin, work, *args, "--allow-paid-fallback", env=env)
    assert proc.returncode == 0 and doc["route"]["billing"] == "api_key", (doc, proc.stderr)
    proc, doc = review(craze_bin, work, "--provider", "codex", "inspect", env={"CRAZE_SESSION_PROVIDER": "codex"})
    assert proc.returncode == 2 and doc["error"]["kind"] == "usage", doc


@pytest.mark.parametrize("script,billing", [("codex-apikey", "api_key"), ("codex-paid-endpoint", "metered")])
def test_codex_billing_uses_host_account(craze_bin, fake_agent_bin, tmp_path, script, billing):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, script)
    args = ("--provider", "codex", "--allow-same-provider", "inspect")
    proc, doc = review(craze_bin, work, *args)
    assert proc.returncode == 3 and doc["attempts"][0]["reason"] == "paid_blocked", doc
    proc, doc = review(craze_bin, work, *args, "--allow-paid-fallback")
    assert proc.returncode == 0 and doc["route"]["billing"] == billing, (proc.stderr, doc)
    assert doc["attempts"][0]["billing"] == billing and not doc["route"]["provisional"], doc


def test_bundle_only_from_real_cli(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-basic")
    (work / "changed").write_text("line\n" * 950)
    proc, doc = review(craze_bin, work, "--bundle-only", "--changes-since", "HEAD")
    assert proc.returncode == 0 and not doc["inlined"], (proc.stderr, doc)
    spill = Path(doc["bundleFile"])
    try:
        assert doc["lines"] >= 950 and doc["bytes"] == spill.stat().st_size
        assert doc["files"][0]["first"] <= doc["files"][0]["last"]
    finally:
        spill.unlink()
        spill.parent.rmdir()


def test_signal_during_second_host_start(craze_bin, fake_agent_bin, tmp_path):
    import signal
    import time

    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-quota")
    home = Path(os.environ["CRAZE_HOME"])
    marker = tmp_path / "second-started"
    delayed = tmp_path / "slow-grok"
    # The marker proves the first attempt was already cleaned up and the
    # second provider is in its startup handshake when the signal arrives.
    delayed.write_text(f"#!/bin/sh\nprintf '%s\\n' \"$$\" > {shlex.quote(str(marker))}\nexec sleep 90\n")
    delayed.chmod(0o700)
    cfg = home / "config.toml"
    cfg.write_text(cfg.read_text().replace(f'grok = "{fake_agent_bin}"', f'grok = "{delayed}"'))
    proc = subprocess.Popen(
        [str(craze_bin), "review", "-C", str(work), "--target", "test", "--allow-same-provider",
         "--timeout", "2m", "--json", "check"],
        stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        env={**os.environ, "CODEX_API_KEY": ""},
    )
    try:
        end = time.monotonic() + 30
        while not marker.exists() and proc.poll() is None and time.monotonic() < end:
            time.sleep(0.025)
        assert marker.exists(), "fallback provider did not start"
        proc.send_signal(signal.SIGTERM)
        out, err = proc.communicate(timeout=30)
        doc = json.loads(out)
        assert proc.returncode == 3 and doc["status"] == "cancelled", (doc, err)
        assert [a["provider"] for a in doc["attempts"]] == ["codex", "grok"], doc
        with pytest.raises(ProcessLookupError):
            os.kill(int(marker.read_text()), 0)
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=30)


def test_codex_subscription_refusal_falls_back_to_native_plan(
    craze_bin, fake_agent_bin, tmp_path
):
    from datetime import UTC, datetime, timedelta
    import tomllib

    from sse_fixture import SSEFixture, answer, call_step, write_native_config

    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-subscription-refused")
    home = Path(os.environ["CRAZE_HOME"])
    cfg = home / "config.toml"
    cfg.write_text(
        cfg.read_text().replace(
            'provider = "grok"\nmodel = "kimi-k3"',
            'provider = "native"\nmodel = "chatgpt/gpt-6.2-sol"',
        )
    )
    native = home / "native"
    auth = native / "auth"
    auth.mkdir(parents=True)

    def write(path, obj):
        path.write_text(json.dumps(obj))
        path.chmod(0o600)

    client, subject = "app_review_fixture", "review-subject"
    now = datetime.now(UTC)
    catalog = (
        Path(__file__).resolve().parents[2] / "internal/harness/modeltable/catalog.toml"
    )
    version = tomllib.loads(catalog.read_text())["chatgpt_defaults"][
        "models_client_version"
    ]
    write(
        auth / "chatgpt-client.json",
        dict(client_id=client, subject=subject, plan_usage=True, notice_shown=True),
    )
    write(
        auth / "chatgpt.json",
        dict(
            version=1,
            client_id=client,
            subject=subject,
            issuer="https://auth.openai.com",
            scopes=["openid", "offline_access", "chatgpt.tokens.use.direct"],
            access_token="fixture-access",
            refresh_token="fixture-refresh",
            id_token="fixture-id",
            access_expires_at=(now + timedelta(hours=1)).isoformat(),
            incarnation="review-1",
            generation=1,
        ),
    )
    write(
        native / "chatgpt-models.json",
        dict(
            version=1,
            client_id=client,
            subject=subject,
            client_version=version,
            fetched_at=now.isoformat(),
            models=[
                dict(
                    slug="gpt-6.2-sol",
                    display_name="Fixture Sol",
                    context_window=200000,
                    efforts=["low"],
                    default_effort="low",
                )
            ],
        ),
    )
    server = SSEFixture().start()
    paid = SSEFixture().start()
    try:
        write_native_config(native, paid.base_url, alias="paid-child")
        models = native / "models.toml"
        models.write_text(
            models.read_text().replace("catalog = false", "catalog = true")
        )
        server.set_script(
            [
                call_step(
                    "agent",
                    {
                        "description": "delegate",
                        "prompt": "review",
                        "model": "paid-child",
                    },
                ),
                answer("native review complete"),
            ]
        )
        proc, doc = review(
            craze_bin,
            work,
            "--target",
            "test",
            "--allow-same-provider",
            "inspect",
            env={
                "CRAZE_TEST_CHATGPT_API": server.base_url,
                "CRAZE_TEST_CHATGPT_ISSUER": server.base_url.removesuffix("/v1"),
            },
        )
        assert proc.returncode == 0, (doc, proc.stderr)
        assert [a["provider"] for a in doc["attempts"]] == ["codex", "native"], doc
        assert doc["attempts"][0]["kind"] == "auth" and doc["dirtyFiles"] == [], doc
        assert "native review complete" in doc["message"], doc
        assert len(server.requests) == 2
        for req in server.requests:
            (namespace,) = req.body["tools"]
            assert namespace["name"] == "craze"
            assert {t["name"] for t in namespace["tools"]} == {"read", "grep", "glob"}
        assert "agent" in json.dumps(server.requests[-1].input)
        assert not paid.requests
    finally:
        server.close()
        paid.close()


def test_explicit_cap_covers_routing_lookup(craze_bin, tmp_path):
    home = tmp_path / "routed-home"
    home.mkdir()
    os.mkfifo(home / "config.toml", 0o600)
    proc = subprocess.run(
        [
            str(craze_bin),
            "review",
            "--target",
            "sol",
            "--timeout",
            "150ms",
            "--json",
            "inspect",
        ],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        timeout=10,
        env={**os.environ, "CRAZE_HOME": str(home)},
    )
    doc = json.loads(proc.stdout)
    assert proc.returncode == 5 and doc["status"] == "timed_out" and doc["stopping"], (
        doc,
        proc.stderr,
    )
    assert doc["attempts"] == [], doc


def test_paid_second_candidate_requires_opt_in(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-quota")
    args = ("--target", "test", "--allow-same-provider", "inspect")
    # grok bills the API when an xAI key is set and no grok sign-in is stored
    # (resolve_cmd.go's billing facts): the isolated HOME has none.
    env = {"XAI_API_KEY": "fixture-paid-credential"}
    proc, doc = review(craze_bin, work, *args, env=env)
    assert proc.returncode == 3 and [a["provider"] for a in doc["attempts"]] == [
        "codex"
    ], doc
    proc, doc = review(craze_bin, work, *args, "--allow-paid-fallback", env=env)
    assert proc.returncode == 0 and doc["attempts"][1]["billing"] == "api_key", doc


def test_closed_stdout_preserves_full_file(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-basic")
    out = tmp_path / "review.md"
    readfd, writefd = os.pipe()
    os.close(readfd)
    with os.fdopen(writefd, "wb") as writer:
        p = subprocess.run(
            [
                str(craze_bin),
                "review",
                "-C",
                str(work),
                "--provider",
                "grok",
                "--allow-same-provider",
                "--out",
                str(out),
                "check all the bytes",
            ],
            stdin=subprocess.DEVNULL,
            stdout=writer,
            stderr=subprocess.PIPE,
            env={**os.environ, "CRAZE_FAKE_SCRIPT": "echo"},
            timeout=30,
        )
    assert p.returncode == 1 and "check all the bytes" in out.read_text(), p.stderr


def test_index_damage_preserves_review(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-basic")
    (work / "new").write_text("original")
    subprocess.run(["git", "-C", str(work), "add", "new"], check=True)
    out = tmp_path / "review.md"
    proc, doc = review(
        craze_bin,
        work,
        "--provider",
        "grok",
        "--allow-same-provider",
        "--out",
        str(out),
        "inspect",
        env={"CRAZE_FAKE_SCRIPT": "review-damaged-index"},
    )
    assert (
        proc.returncode == 3
        and doc["error"]["kind"] == "dirty_tree"
        and "index" in doc["dirtyFiles"]
    ), (doc, proc.stderr)
    assert doc["message"] == out.read_text() and "review retained" in doc["message"], (
        doc
    )


def test_wire_effort_clamp(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-model-multipage")
    proc, doc = review(
        craze_bin,
        work,
        "--provider",
        "codex",
        "--model",
        "gpt-6.2-sol",
        "--allow-same-provider",
        "--effort",
        "xhigh",
        "inspect",
    )
    assert proc.returncode == 0 and doc["attempts"][0]["effectiveEffort"] == "high", (
        doc,
        proc.stderr,
    )


def test_invalid_ref_before_unavailable_route(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-basic")
    for ref in ("--bad", "unresolved-revision"):
        proc, doc = review(
            craze_bin,
            work,
            "--provider",
            "codex",
            "--allow-same-provider",
            "--changes-since=" + ref,
            env={"CODEX_API_KEY": "fixture"},
        )
        assert proc.returncode == 2 and doc["error"]["kind"] == "usage", (
            doc,
            proc.stderr,
        )


@pytest.mark.parametrize("clear_env", [False, True])
def test_fallback_reaps_adapter_created_session(craze_bin, fake_agent_bin, tmp_path, clear_env):
    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-quota")
    home = Path(os.environ["CRAZE_HOME"])
    marker = tmp_path / "helper.pid"
    child_env = {} if clear_env else None
    wrapper = home / "fake-codex"
    wrapper.write_text(
        f"#!{sys.executable}\nimport os, subprocess\n"
        f"helper=subprocess.Popen(['sleep','45'],env={child_env!r},start_new_session=True,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)\n"
        f"open({str(marker)!r},'w').write(str(helper.pid))\n"
        f"os.execv({str(fake_agent_bin)!r},[{str(fake_agent_bin)!r},'-script','codex-quota',*__import__('sys').argv[1:]])\n"
    )
    proc, doc = review(
        craze_bin, work, "--target", "test", "--allow-same-provider", "inspect"
    )
    assert proc.returncode == 0 and len(doc["attempts"]) == 2, (doc, proc.stderr)
    ps = subprocess.run(
        ["ps", "-p", marker.read_text(), "-o", "stat="], capture_output=True, text=True
    )
    assert ps.returncode != 0 or ps.stdout.strip().startswith("Z"), ps.stdout


@pytest.mark.parametrize("check", ["clean", "dirty", "unverified"])
@pytest.mark.parametrize("interrupt", [True, False])
def test_settled_text_survives_command_end_during_integrity_check(
    craze_bin, fake_agent_bin, tmp_path, interrupt, check
):
    import shutil
    import signal
    import time

    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-basic")
    programs = tmp_path / "programs"
    programs.mkdir()
    seen, checking, release = (tmp_path / name for name in ("seen", "checking", "release"))
    git_wrapper = programs / "git"
    git_wrapper.write_text(
        f"#!{sys.executable}\nimport os, sys, time\nfrom pathlib import Path\n"
        f"if 'status' in sys.argv:\n"
        f"    if Path({str(seen)!r}).exists():\n"
        f"        Path({str(checking)!r}).touch()\n"
        f"        until = time.monotonic() + 15\n"
        f"        while not Path({str(release)!r}).exists() and time.monotonic() < until: time.sleep(.02)\n"
        f"        if {check == 'unverified'!r}: sys.exit(3)\n"
        f"    Path({str(seen)!r}).touch()\n"
        f"os.execv({shutil.which('git')!r}, ['git', *sys.argv[1:]])\n"
    )
    git_wrapper.chmod(0o700)
    path = tmp_path / "report.md"
    args = [str(craze_bin), "review", "--json", "-C", str(work), "--provider", "grok",
            "--allow-same-provider", "--out", str(path), "--dirty-check", "fail" if check == "unverified" else "warn",
            "--timeout", "20s" if interrupt else "4s", "inspect"]
    started = time.monotonic()
    proc = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            env={**os.environ, "PATH": str(programs) + os.pathsep + os.environ["PATH"],
                                 "CRAZE_FAKE_SCRIPT": "dirty_tree" if check == "dirty" else "echo"})
    try:
        while not checking.exists() and proc.poll() is None and time.monotonic() - started < 10:
            time.sleep(.02)
        assert checking.exists(), proc.poll()
        if interrupt:
            proc.send_signal(signal.SIGTERM)
        else:
            time.sleep(max(0, started + 4.2 - time.monotonic()))
        release.touch()
        out, err = proc.communicate(timeout=10)
        doc = json.loads(out)
        assert proc.returncode == (3 if interrupt or check == "unverified" else 5), (doc, err)
        assert doc["attempts"][0]["status"] == "completed", doc
        assert doc["message"] == path.read_text() and ("review retained" if check == "dirty" else "inspect") in doc["message"], doc
        if check == "unverified":
            assert doc["status"] == "failed" and doc["error"]["kind"] == "unobserved" and doc["incompleteCheck"], doc
        else:
            assert bool(doc["dirtyFiles"]) == (check == "dirty") and doc["stopping"], doc
    finally:
        release.touch()
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=10)


@pytest.mark.skipif(sys.platform != "linux", reason="tests Linux subreaper adoption")
def test_fallback_verifies_orphan_handoff_and_ignores_unrelated_session(
    craze_bin, fake_agent_bin, tmp_path
):
    import time

    work = tmp_path / "repo"
    configure(work, fake_agent_bin, "codex-quota")
    wrapper = Path(os.environ["CRAZE_HOME"]) / "fake-codex"
    arrived, release, survivor = (tmp_path / name for name in ("arrived", "release", "survivor"))
    # A short-lived intermediate leaves a new session with a cleared
    # environment. Neither the session ID nor the marker ties it to its host.
    intermediate = (
        "import subprocess;"
        "p=subprocess.Popen(['sleep','40'],env={},start_new_session=True,"
        "stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL);"
        f"open({str(survivor)!r},'w').write(str(p.pid))"
    )
    wrapper.write_text(
        f"#!{sys.executable}\nimport os, subprocess, sys, time\nfrom pathlib import Path\n"
        f"Path({str(arrived)!r}).touch()\n"
        f"while not Path({str(release)!r}).exists(): time.sleep(.01)\n"
        f"subprocess.run([sys.executable,'-c',{intermediate!r}], check=True)\n"
        f"os.execv({str(fake_agent_bin)!r},[{str(fake_agent_bin)!r},'-script','codex-quota',*sys.argv[1:]])\n"
    )
    cmd = [str(craze_bin), "review", "--json", "-C", str(work), "--target", "test",
           "--allow-same-provider", "inspect"]
    review_proc = subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                   env={**os.environ, "CRAZE_FAKE_SCRIPT": "echo", "CODEX_API_KEY": ""})
    bystander = None
    try:
        until = time.monotonic() + 15
        while not arrived.exists() and review_proc.poll() is None and time.monotonic() < until:
            time.sleep(.02)
        assert arrived.exists()
        bystander = subprocess.Popen(["sleep", "40"], start_new_session=True)
        release.touch()
        out, err = review_proc.communicate(timeout=30)
        doc = json.loads(out)
        assert review_proc.returncode == 0 and len(doc["attempts"]) == 2, (doc, err)
        assert bystander.poll() is None
        with pytest.raises(ProcessLookupError):
            os.kill(int(survivor.read_text()), 0)
    finally:
        release.touch()
        if bystander is not None:
            bystander.terminate()
            bystander.wait(timeout=5)
        if review_proc.poll() is None:
            review_proc.kill()
            review_proc.wait(timeout=5)


@pytest.mark.parametrize("merge_stderr", [False, True])
@pytest.mark.parametrize("interrupt", [False, True])
def test_blocked_stdout_keeps_file_and_observes_command_end(
    craze_bin, fake_agent_bin, tmp_path, interrupt, merge_stderr
):
    import signal
    import time

    work = tmp_path / "repo"
    configure(work, fake_agent_bin, "codex-basic")
    path = tmp_path / "review.md"
    brief = tmp_path / "brief"
    brief.write_text("r" * (180 * 1024) + " end of report")
    args = [str(craze_bin), "review", "-C", str(work), "--provider", "grok",
            "--allow-same-provider", "--out", str(path), "--prompt-file", str(brief),
            "--timeout", "25s" if interrupt else "5s"]
    proc = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT if merge_stderr else subprocess.PIPE,
                            env={**os.environ, "CRAZE_FAKE_SCRIPT": "echo"})
    try:
        end = time.monotonic() + 12
        while not path.exists() and proc.poll() is None and time.monotonic() < end:
            time.sleep(.02)
        assert path.exists() and path.read_text().endswith(brief.read_text())
        if interrupt:
            proc.send_signal(signal.SIGTERM)
        # Leave the pipe open and unread until after wait.
        assert proc.wait(timeout=10) == (3 if interrupt else 5)
    finally:
        if proc.poll() is None:
            proc.kill()
        proc.communicate(timeout=5)


def test_review_finishing_during_signal_preserves_completed_attempt(craze_bin, fake_agent_bin, tmp_path):
    import signal
    import time

    work = tmp_path / "repo"
    configure(work, fake_agent_bin, "codex-basic")
    received, report = tmp_path / "submitted", tmp_path / "review.md"
    proc = subprocess.Popen(
        [str(craze_bin), "review", "--json", "-C", str(work), "--provider", "grok",
         "--allow-same-provider", "--out", str(report), "inspect"],
        stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        env={**os.environ, "CRAZE_FAKE_SCRIPT": "review-complete-on-cancel",
             "CRAZE_FAKE_DUMP_PROMPTS": str(received)},
    )
    try:
        deadline = time.monotonic() + 15
        while not received.exists() and proc.poll() is None and time.monotonic() < deadline:
            time.sleep(.02)
        assert received.exists()
        proc.send_signal(signal.SIGTERM)
        out, err = proc.communicate(timeout=15)
        doc = json.loads(out)
        assert proc.returncode == 3 and doc["status"] == "cancelled" and doc["stopping"], (doc, err)
        assert doc["attempts"][0]["status"] == "completed", doc
        assert doc["message"] == report.read_text() == "echo: review finished during cancellation"
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=5)


def test_unfinished_review_preserves_prior_file(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "repo"
    configure(work, fake_agent_bin, "codex-basic")
    report = tmp_path / "review.md"
    report.write_text("earlier complete review")
    args = ["--provider", "grok", "--allow-same-provider", "--out", str(report), "inspect"]
    env = {"CRAZE_FAKE_SCRIPT": "review-short"}
    proc, doc = review(craze_bin, work, *args, env=env)
    assert proc.returncode == 3 and doc["message"] == "unfinished review" and "outPath" not in doc
    human = subprocess.run([str(craze_bin), "review", "-C", str(work), *args],
                           stdin=subprocess.DEVNULL, capture_output=True, env={**os.environ, **env}, timeout=30)
    assert human.returncode == 3 and human.stdout == b"" and report.read_text() == "earlier complete review"


def test_infrastructure_json_waits_for_slow_reader(craze_bin, fake_agent_bin, tmp_path):
    import select

    work = tmp_path / "repo"
    configure(work, fake_agent_bin, "codex-basic")
    config = Path(os.environ["CRAZE_HOME"]) / "config.toml"
    config.write_text('[agents]\ngrok="/no/such/craze-test-adapter"\n')
    rd, wr = os.pipe()
    with os.fdopen(rd, "rb", buffering=0) as reader, os.fdopen(wr, "wb", buffering=0) as writer:
        os.set_blocking(wr, False)
        filled = 0
        try:
            while True:
                filled += os.write(wr, b"x" * 4096)
        except BlockingIOError:
            pass
        os.set_blocking(wr, True)
        args = [str(craze_bin), "review", "--json", "--provider", "grok", "--allow-same-provider",
                "--timeout", "10s", "-C", str(work), "inspect"]
        proc = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=writer, stderr=subprocess.PIPE)
        try:
            assert select.select([proc.stderr], [], [], 5)[0]
            assert b"binary_missing" in proc.stderr.readline()
            # Wait until routing has emitted its diagnostic and the error body
            # is waiting behind the bytes that were already in the pipe.
            with pytest.raises(subprocess.TimeoutExpired):
                proc.wait(timeout=.15)
            while filled:
                filled -= len(reader.read(min(filled, 4096)))
            _, diag = proc.communicate(timeout=5)
            writer.close()
            assert proc.returncode == 1 and json.loads(reader.read())["error"]["kind"] == "config", diag
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)


def _seed_chatgpt_native_plan(home: Path) -> None:
    from datetime import UTC, datetime, timedelta
    import tomllib

    native = home / "native"
    auth = native / "auth"
    auth.mkdir(parents=True, exist_ok=True)

    def write(path: Path, obj: dict) -> None:
        path.write_text(json.dumps(obj))
        path.chmod(0o600)

    client, subject = "app_review_fixture", "review-subject"
    now = datetime.now(UTC)
    catalog = (
        Path(__file__).resolve().parents[2] / "internal/harness/modeltable/catalog.toml"
    )
    version = tomllib.loads(catalog.read_text())["chatgpt_defaults"][
        "models_client_version"
    ]
    write(
        auth / "chatgpt-client.json",
        dict(client_id=client, subject=subject, plan_usage=True, notice_shown=True),
    )
    write(
        auth / "chatgpt.json",
        dict(
            version=1,
            client_id=client,
            subject=subject,
            issuer="https://auth.openai.com",
            scopes=["openid", "offline_access", "chatgpt.tokens.use.direct"],
            access_token="fixture-access",
            refresh_token="fixture-refresh",
            id_token="fixture-id",
            access_expires_at=(now + timedelta(hours=1)).isoformat(),
            incarnation="review-1",
            generation=1,
        ),
    )
    write(
        native / "chatgpt-models.json",
        dict(
            version=1,
            client_id=client,
            subject=subject,
            client_version=version,
            fetched_at=now.isoformat(),
            models=[
                dict(
                    slug="gpt-6.2-sol",
                    display_name="Fixture Sol",
                    context_window=200000,
                    efforts=["low"],
                    default_effort="low",
                )
            ],
        ),
    )


def test_codex_quota_skips_native_chatgpt_and_is_stateless(
    craze_bin, fake_agent_bin, tmp_path
):
    from sse_fixture import SSEFixture, answer

    work = tmp_path / "work"
    configure(work, fake_agent_bin, "codex-quota")
    home = Path(os.environ["CRAZE_HOME"])
    _seed_chatgpt_native_plan(home)
    wrapper = home / "fake-codex"

    server = SSEFixture().start()
    try:
        server.set_script([answer("native should not run")])
        chatgpt_env = {
            "CRAZE_TEST_CHATGPT_API": server.base_url,
            "CRAZE_TEST_CHATGPT_ISSUER": server.base_url.removesuffix("/v1"),
        }

        # 1. ChatGPT-only target: codex-quota skips native/chatgpt/gpt-6.2-sol and exits 3.
        (home / "config.toml").write_text(
            f'[agents]\ncodex = "{wrapper}"\ngrok = "{fake_agent_bin}"\n'
            '[targets.test]\nmaker = "openai"\neffort = "low"\n'
            '[[targets.test.routes]]\nprovider = "codex"\nmodel = "gpt-6.2-sol"\nbilling = "subscription"\n'
            '[[targets.test.routes]]\nprovider = "native"\nmodel = "chatgpt/gpt-6.2-sol"\nbilling = "subscription"\n'
        )
        # Prove native/chatgpt/gpt-6.2-sol was eligible preflight before runtime skip.
        res_proc = subprocess.run(
            [str(craze_bin), "resolve", "--target", "test", "--allow-same-provider", "--json"],
            env={**os.environ, "CODEX_API_KEY": "", **chatgpt_env},
            stdin=subprocess.DEVNULL, capture_output=True, timeout=30,
        )
        assert res_proc.returncode == 0, res_proc.stderr
        resolved = json.loads(res_proc.stdout)
        assert [r["provider"] for r in resolved["routes"]] == ["codex", "native"], resolved

        proc, doc = review(
            craze_bin, work, "--target", "test", "--allow-same-provider", "inspect",
            env=chatgpt_env,
        )
        assert proc.returncode == 3, (doc, proc.stderr)
        assert [a["provider"] for a in doc["attempts"]] == ["codex"], doc
        assert doc["error"]["kind"] == "quota", doc
        assert doc["skipped"] == [
            {
                "target": "test",
                "provider": "native",
                "model": "chatgpt/gpt-6.2-sol",
                "reason": "quota_pool_exhausted",
            }
        ], doc
        assert b"craze review: skipped test native quota_pool_exhausted" in proc.stderr, proc.stderr
        assert not server.requests

        # 2. Stateless per-run: a second invocation tries codex first again.
        proc2, doc2 = review(
            craze_bin, work, "--target", "test", "--allow-same-provider", "inspect",
            env=chatgpt_env,
        )
        assert proc2.returncode == 3 and [a["provider"] for a in doc2["attempts"]] == ["codex"], doc2
        assert doc2["skipped"] == doc["skipped"], doc2
        assert not server.requests

        # 3. With a distinct-pool grok route after native/chatgpt, jumps straight to grok attempt 2.
        (home / "config.toml").write_text(
            f'[agents]\ncodex = "{wrapper}"\ngrok = "{fake_agent_bin}"\n'
            '[targets.test]\nmaker = "openai"\neffort = "low"\n'
            '[[targets.test.routes]]\nprovider = "codex"\nmodel = "gpt-6.2-sol"\nbilling = "subscription"\n'
            '[[targets.test.routes]]\nprovider = "native"\nmodel = "chatgpt/gpt-6.2-sol"\nbilling = "subscription"\n'
            '[[targets.test.routes]]\nprovider = "grok"\nmodel = "kimi-k3"\nbilling = "subscription"\n'
        )
        proc3, doc3 = review(
            craze_bin, work, "--target", "test", "--allow-same-provider", "inspect",
            env=chatgpt_env,
        )
        assert proc3.returncode == 0, (doc3, proc3.stderr)
        assert [a["provider"] for a in doc3["attempts"]] == ["codex", "grok"], doc3
        assert doc3["skipped"] == doc["skipped"], doc3
        assert b"craze review: attempt 2 grok/kimi-k3" in proc3.stderr, proc3.stderr
        assert not server.requests

        # 4. sessionBudgetExceeded does NOT poison pool: native/chatgpt still runs.
        wrapper.write_text(
            f"#!/bin/sh\nexec {shlex.quote(str(fake_agent_bin))} -script codex-session-budget \"$@\"\n"
        )
        wrapper.chmod(0o700)
        server.set_script([answer("native after session budget")])
        proc4, doc4 = review(
            craze_bin, work, "--target", "test", "--allow-same-provider", "inspect",
            env=chatgpt_env,
        )
        assert proc4.returncode == 0, (doc4, proc4.stderr)
        assert [a["provider"] for a in doc4["attempts"]] == ["codex", "native"], doc4
        assert "skipped" not in doc4, doc4
        assert len(server.requests) == 1

        # 5. codex-apikey-quota under --allow-paid-fallback does NOT poison chatgpt_subscription.
        wrapper.write_text(
            f"#!/bin/sh\nexec {shlex.quote(str(fake_agent_bin))} -script codex-apikey-quota \"$@\"\n"
        )
        wrapper.chmod(0o700)
        server.set_script([answer("native after codex api key quota")])
        proc5, doc5 = review(
            craze_bin, work, "--target", "test", "--allow-same-provider", "--allow-paid-fallback", "inspect",
            env=chatgpt_env,
        )
        assert proc5.returncode == 0, (doc5, proc5.stderr)
        assert [a["provider"] for a in doc5["attempts"]] == ["codex", "native"], doc5
        assert doc5["attempts"][0]["billing"] == "api_key", doc5
        assert "skipped" not in doc5, doc5
        assert len(server.requests) == 2
    finally:
        server.close()


def test_builtin_grok_target_resolve_and_review(craze_bin, fake_agent_bin, tmp_path):
    work = tmp_path / "work"
    subprocess.run(["git", "init", "--quiet", work], check=True)
    home = Path(os.environ["CRAZE_HOME"])
    home.mkdir(parents=True, exist_ok=True)
    grok_wrap = home / "fake-grok-target"
    grok_wrap.write_text(
        f"#!/bin/sh\nexec {shlex.quote(str(fake_agent_bin))} -script grok-target \"$@\"\n"
    )
    grok_wrap.chmod(0o700)
    # No [targets.grok] stanza: uses the built-in opt-in grok target.
    (home / "config.toml").write_text(f'[agents]\ngrok = "{grok_wrap}"\n')

    env = {
        **os.environ,
        "CRAZE_SESSION_PROVIDER": "",
        "GROK_AGENT": "",
        "CURSOR_API_KEY": "",
        "XAI_API_KEY": "",
        "GROK_CODE_XAI_API_KEY": "",
    }
    res_proc = subprocess.run(
        [str(craze_bin), "resolve", "--target", "grok", "--json"],
        env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=30,
    )
    assert res_proc.returncode == 0, res_proc.stderr
    resolved = json.loads(res_proc.stdout)
    assert resolved["kind"] == "target" and resolved["capSeconds"] == 1200, resolved
    assert resolved["routes"][0]["provider"] == "grok", resolved
    assert resolved["routes"][0]["model"] == "grok-4.7", resolved
    assert resolved["routes"][0]["version"] == "4.7", resolved
    assert resolved["routes"][0]["billing"] == "subscription", resolved
    assert resolved["routes"][0]["effort"] == "high", resolved

    res46 = subprocess.run(
        [str(craze_bin), "resolve", "--target", "grok@4.6", "--json"],
        env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=30,
    )
    assert res46.returncode == 0, res46.stderr
    resolved46 = json.loads(res46.stdout)
    assert resolved46["routes"][0]["model"] == "grok-4.6", resolved46
    assert resolved46["routes"][0]["version"] == "4.6", resolved46

    argv_dump = tmp_path / "grok-argv.txt"
    calls_dump = tmp_path / "grok-calls.txt"
    proc, doc = review(
        craze_bin,
        work,
        "--target",
        "grok",
        "--allow-same-provider",
        "inspect",
        env={
            **env,
            "CRAZE_FAKE_DUMP_ARGV": str(argv_dump),
            "CRAZE_FAKE_DUMP_CALLS": str(calls_dump),
        },
    )
    assert proc.returncode == 0, (doc, proc.stderr)
    assert doc["status"] == "completed", doc
    assert doc["route"]["provider"] == "grok" and doc["route"]["model"] == "grok-4.7", doc
    assert doc["attempts"][0]["effectiveModel"] == "grok-4.7", doc
    assert doc["dirtyFiles"] == [] and "skipped" not in doc, doc
    argv_lines = argv_dump.read_text().splitlines()
    assert "--always-approve" not in argv_lines and "--yolo" not in argv_lines, argv_lines
    assert "session/set_mode" in calls_dump.read_text(), calls_dump.read_text()
