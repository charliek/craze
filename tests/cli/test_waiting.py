"""The waiting commands end to end (plan 041 §3.1-§3.4, §7 W2): `craze new
--wait`, `craze send`, `craze wait` and `craze stop` through the built binary
over the fake agent.

`craze new --wait` starts its session's host itself -- no hub -- detached and
unattended, so the host carries the test's marker (conftest's host_cleanup
finds anything a case leaves), and finds the fake agent through `[agents]` in
the test's config, as no agent binary crosses to it. Every case stops the
sessions it starts and checks they have gone. Each step has a bound of its
own.
"""

from __future__ import annotations

import errno
import json
import os
import re
import signal
import subprocess
import sys
import threading
import time
from collections.abc import Callable
from pathlib import Path
from urllib.parse import quote

import pytest

from conftest import PS_TIMEOUT, REMOVED_CONFIG_ENV, TEST_HOST_IDLE_EXIT, _argv, _environ, marker_pids, pid_alive
from sse_fixture import SSEFixture, Step, answer, call_step, plan_path_in, write_native_config
from test_detach import _entries
from test_native import alive, gone, until_alive

WAIT = 10.0


def _config(fake_agent_bin: Path) -> None:
    """The test's config.toml: the suite's idle exit, and the fake agent as
    grok -- the only way a host craze new --wait starts can find it."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    (craze_home / "config.toml").write_text(
        f'host_idle_exit = "{TEST_HOST_IDLE_EXIT}"\nhost_idle_exit_unattended = "{TEST_HOST_IDLE_EXIT}"\n\n[agents]\ngrok = "{fake_agent_bin}"\n',
        encoding="utf-8",
    )


def _craze(craze_bin: Path, *args: str, script: str = "echo", stdin: bytes | None = None) -> subprocess.CompletedProcess[bytes]:
    """craze with no terminal, in the test's environment and the fake agent's
    script; stdin is /dev/null unless given."""
    env = os.environ.copy()
    env["CRAZE_FAKE_SCRIPT"] = script
    return subprocess.run(
        [str(craze_bin), *args],
        input=stdin,
        stdin=subprocess.DEVNULL if stdin is None else None,
        capture_output=True,
        env=env,
        timeout=6 * WAIT,
    )


def _home() -> Path:
    return Path(os.environ["HOME"])


def _stop(craze_bin: Path, short: str) -> None:
    """craze stop, and the session's host gone from the registry within WAIT."""
    out = _craze(craze_bin, "stop", short)
    assert out.returncode == 0 and out.stdout == f"stopped {short}\n".encode(), out
    deadline = time.monotonic() + WAIT
    while any(e.get("crazeSessionId", "").endswith(short) for e in _entries(_home())):
        assert time.monotonic() < deadline, f"session {short}'s host is still registered"
        time.sleep(0.05)


def test_new_wait_then_send_wait_and_stop(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A task handed to a new unattended session returns its result; craze
    send continues it -- without --wait, then followed with craze wait from
    the handle it printed, and with --wait from a prompt file it removes, and
    from stdin -- craze stop ends it, and craze wait then names the reload."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()

    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "first", "task")
    assert out.returncode == 0 and out.stderr == b"", out
    res = json.loads(out.stdout)
    assert res["status"] == "completed" and res["message"] == "echo: first task" and res["turn"] == "turn-1", res
    short = res["short"]
    (entry,) = [e for e in _entries(_home()) if e.get("crazeSessionId") == res["session"]]
    assert entry["workspace"] == str(work) and not entry.get("requestId"), entry
    if sys.platform == "linux":
        argv = _argv(entry["pid"])
        assert "--unattended" in argv and "--no-host-status" in argv, argv
        assert not any(a.startswith("--agent-bin") for a in argv), argv

    out = _craze(craze_bin, "send", short, "second")
    m = re.fullmatch(rb"started turn-2\nnext: craze wait " + short.encode() + rb" --from (\S+)\n", out.stdout)
    assert out.returncode == 0 and m is not None, out
    out = _craze(craze_bin, "wait", short, "--from", m.group(1).decode(), "--json")
    res = json.loads(out.stdout)
    assert out.returncode == 0 and res["status"] == "completed", out
    assert res["turn"] == "turn-2" and res["message"] == "echo: second" and "partial" not in res, res

    task = tmp_path / "task.md"
    task.write_text("third, from a file\n", encoding="utf-8")
    out = _craze(craze_bin, "send", short, "--wait", "--prompt-file", str(task), "--remove-prompt-file")
    assert out.returncode == 0 and out.stdout.startswith(b"echo: third, from a file\n---\ncompleted \xc2\xb7 "), out
    assert not task.exists()
    out = _craze(craze_bin, "send", short, "--wait", "--json", stdin=b"fourth, piped\n")
    res = json.loads(out.stdout)
    assert out.returncode == 0 and res["message"] == "echo: fourth, piped" and res["turn"] == "turn-4", out

    _stop(craze_bin, short)
    out = _craze(craze_bin, "wait", short)
    assert out.returncode == 1 and out.stdout == b"", out
    assert out.stderr == f"craze wait: the session has ended (craze send {short} <prompt> reloads it)\n".encode(), out


def test_send_reloads_a_stopped_session(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """craze send to a session craze new --wait started and craze stop ended
    loads it again -- unattended, the session's own id -- and runs the
    prompt there."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "--plan", "-C", str(work), "plan it")
    res = json.loads(out.stdout)
    assert out.returncode == 0 and res["status"] == "completed", out
    session, short = res["session"], res["short"]
    _stop(craze_bin, short)

    out = _craze(craze_bin, "send", short, "--wait", "--json", "now do it", script="load")
    res = json.loads(out.stdout)
    assert out.returncode == 0 and res["status"] == "completed" and res["session"] == session, out
    assert res["message"] == "echo: now do it", res
    (entry,) = [e for e in _entries(_home()) if e.get("crazeSessionId") == session]
    if sys.platform == "linux":
        argv = _argv(entry["pid"])
        assert f"--load={session}" in argv and "--unattended" in argv and "--plan" in argv, argv
    _stop(craze_bin, short)


def test_the_prompt_rules(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """No prompt (stdin /dev/null), words beside --prompt-file, an empty one
    and plain craze new's --wait-only flags are usage errors, exit 2, one
    line -- and nothing is started; an id nothing knows is exit 1."""
    _config(fake_agent_bin)
    task = tmp_path / "task.md"
    task.write_text("x", encoding="utf-8")
    for args, want in [
        (["new", "--wait", "--provider", "grok", "-C", str(tmp_path)], b"craze new: needs a prompt"),
        (["new", "--wait", "--provider", "grok", "-C", str(tmp_path), "--prompt-file", str(task), "words"], b"not both"),
        (["new", "--wait", "--provider", "grok", "-C", str(tmp_path), "  "], b"craze new: the prompt is empty"),
        (["new", "--provider", "grok", "-C", str(tmp_path), "--plan"], b"craze new: --plan needs --wait"),
        (["send", "abcd1234", "--max-message", "9", "x"], b"craze send: --max-message needs --wait"),
    ]:
        out = _craze(craze_bin, *args)
        assert out.returncode == 2 and out.stdout == b"" and want in out.stderr and out.stderr.count(b"\n") == 1, (args, out)
    out = _craze(craze_bin, "send", "abcd1234", "hello")
    assert out.returncode == 1 and out.stderr == b"craze send: no session abcd1234\n", out
    assert _entries(_home()) == []


def _process_tree(root: int) -> list[int]:
    """root and every process descending from it, found as a tree kill finds
    them -- each process whose parent is in the tree -- from a snapshot of
    every process's parent: /proc/<pid>/stat on Linux, `ps` on macOS."""
    parents: dict[int, int] = {}
    if sys.platform == "linux":
        for p in Path("/proc").iterdir():
            if not p.name.isdigit():
                continue
            try:
                stat = (p / "stat").read_text(encoding="utf-8", errors="replace")
            except OSError:
                continue
            parents[int(p.name)] = int(stat.rsplit(")", 1)[1].split()[1])
    else:
        out = subprocess.run(["ps", "-A", "-o", "pid=,ppid="], capture_output=True, check=True, timeout=PS_TIMEOUT).stdout
        for line in out.decode().splitlines():
            f = line.split()
            if len(f) == 2 and f[0].isdigit() and f[1].isdigit():
                parents[int(f[0])] = int(f[1])
    tree = [root]
    i = 0
    while i < len(tree):
        tree += [pid for pid, ppid in parents.items() if ppid == tree[i] and pid not in tree]
        i += 1
    return tree


def _open_gate(gate: Path, waiter: subprocess.Popen[bytes]) -> int:
    """The write end of the fake agent's gate FIFO, once the agent has it open
    -- which it does when its first turn reaches its first step -- within
    WAIT; a FIFO no one reads refuses a non-blocking writer (ENXIO)."""
    deadline = time.monotonic() + WAIT
    while True:
        try:
            return os.open(gate, os.O_WRONLY | os.O_NONBLOCK)
        except OSError as e:
            if e.errno != errno.ENXIO:
                raise
        assert waiter.poll() is None, ("craze new --wait exited", waiter.returncode, waiter.communicate())
        assert time.monotonic() < deadline, "the session's turn never reached its first step"
        time.sleep(0.02)


def test_a_tree_kill_cancels_the_turn_and_leaves_the_session(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """Claude Code's TaskStop ends a Bash call by signalling its whole process
    tree, found by parent pid (plan 041 X32, live check L6). craze new
    --wait's host is not in that tree -- it was started through an
    intermediate that exited at once -- so such a kill reaches the command
    alone: it cancels its own turn, `cancelled`, exit 3, and the session goes
    on, its host serving, for craze send to continue."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    gate = tmp_path / "gate"
    os.mkfifo(gate)
    env = os.environ.copy()
    env["CRAZE_FAKE_SCRIPT"] = "long-turn"
    env["CRAZE_FAKE_GATE"] = str(gate)
    waiter = subprocess.Popen(
        [str(craze_bin), "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "a long task"],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
    )
    fd = -1
    try:
        fd = _open_gate(gate, waiter)
        (entry,) = _entries(_home())
        tree = _process_tree(waiter.pid)
        assert entry["pid"] not in tree, ("the host is in the command's process tree", entry["pid"], tree)
        for pid in tree:
            os.kill(pid, signal.SIGTERM)
        out, err = waiter.communicate(timeout=6 * WAIT)
        assert waiter.returncode == 3 and err == b"", (waiter.returncode, out, err)
        res = json.loads(out)
        assert res["status"] == "cancelled" and res["turn"] == "turn-1" and res["session"] == entry["crazeSessionId"], res
        short = res["short"]
        assert pid_alive(entry["pid"]), "the tree kill ended the host"
        assert [e["hostId"] for e in _entries(_home())] == [entry["hostId"]]
        # The next turn's two steps, let through at the gate.
        os.write(fd, b"\x01\x01")
        out = _craze(craze_bin, "send", short, "--wait", "--json", "and on", script="long-turn")
        res = json.loads(out.stdout)
        assert out.returncode == 0 and res["status"] == "completed" and res["turn"] == "turn-2", out
    finally:
        if fd >= 0:
            os.close(fd)
        if waiter.poll() is None:
            waiter.kill()
            waiter.communicate()
    _stop(craze_bin, short)


def _one_object(out: subprocess.CompletedProcess[bytes]) -> dict:
    """The one JSON object a command printed on stdout, on one line."""
    assert out.stdout.count(b"\n") == 1 and out.stdout.endswith(b"\n"), out
    return json.loads(out.stdout)


def _usage_object(out: subprocess.CompletedProcess[bytes], kind: str = "usage") -> None:
    """A usage error under --json: exit 2, one object, the stderr line its words."""
    assert out.returncode == 2 and out.stderr.count(b"\n") == 1, out
    assert _one_object(out) == {"error": {"message": out.stderr.decode().rstrip("\n"), "kind": kind, "retryable": False}}, out


def test_usage_errors_under_json(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """Through the binary's own command line: an unknown flag before and after
    --json, an invalid value, an argument error and a failure before the command
    ran each print one object beside the stderr line, and the prompt's and the
    provider's errors say their kinds. --json as a value, or past `--`, is no
    --json; craze prompt's stream never gets an object. Nothing is started."""
    _config(fake_agent_bin)
    work = str(tmp_path)
    for args in (
        ["wait", "--json", "--nope"],
        ["wait", "--nope", "--json"],
        ["version", "--json"],
        ["--json", "nosuchcommand"],
        ["wait", "abcd1234", "--json", "--timeout", "soon"],
        ["wait", "a", "b", "--json"],
        ["new", "--wait", "--json", "--plan", "--ask", "-C", work, "x"],
    ):
        _usage_object(_craze(craze_bin, *args))
    _usage_object(_craze(craze_bin, "new", "--wait", "--json", "--provider", "nosuch", "-C", work, "x"), "config")
    _usage_object(_craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", work, "  "), "prompt")
    _usage_object(_craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", work), "prompt")
    _usage_object(_craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", work, "--prompt-file", "/no/such/file"), "prompt")
    # Over 512 KiB, from a file: words that long are past the OS's own bound
    # on one argument (Linux: 128 KiB).
    over = tmp_path / "over.md"
    over.write_text("x" * ((512 << 10) + 1), encoding="utf-8")
    _usage_object(_craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", work, "--prompt-file", str(over)), "prompt")
    env = {**os.environ, REMOVED_CONFIG_ENV: "/x"}
    _usage_object(subprocess.run([str(craze_bin), "wait", "abcd1234", "--json"], capture_output=True, env=env, stdin=subprocess.DEVNULL, timeout=WAIT))

    for args in (
        ["wait", "--nope"],
        ["new", "--title", "--json", "--nope"],
        ["new", "-C", "--json", "--nope"],
        ["new", "--wait", "--nope", "--", "--json"],
        ["wait", "--json", "--json=false", "--nope"],
        ["prompt", "--json", "--nope"],
    ):
        out = _craze(craze_bin, *args)
        assert out.returncode == 2 and out.stdout == b"" and out.stderr.count(b"\n") == 1, (args, out)
    assert _entries(_home()) == []


def test_failures_and_endings_say_their_kinds(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A failed turn's `error` is the object, a running ACP agent's JSON-RPC error
    an `agent` kind with no HTTP status; the turn's stop reason is `error`; a
    `craze wait` reading it afterwards says the same; a directory that is not one
    is `workspace`, an id nothing knows `config`."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "go", script="turnfail")
    res = json.loads(out.stdout)
    assert out.returncode == 3 and res["status"] == "failed" and res["stopReason"] == "error", out
    assert res["error"] == {"message": res["error"]["message"], "kind": "agent", "retryable": False}, res
    assert "the turn failed" in res["error"]["message"], res
    short = res["short"]
    out = _craze(craze_bin, "wait", short, "--json")
    again = json.loads(out.stdout)
    assert out.returncode == 3 and again["partial"] is True and again["error"] == res["error"] and again["stopReason"] == "error", out
    _stop(craze_bin, short)

    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", str(work / "nope"), "go")
    assert out.returncode == 1 and _one_object(out)["error"]["kind"] == "workspace", out
    assert _one_object(out)["error"]["retryable"] is False and sorted(_one_object(out)) == ["error"], out
    out = _craze(craze_bin, "wait", "abcd1234", "--json")
    assert out.returncode == 1 and _one_object(out)["error"] == {"message": "no session abcd1234", "kind": "config", "retryable": False}, out
    assert _entries(_home()) == []


def test_an_agent_refusing_the_model_at_the_start(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """grok's -32602 for a --model it does not serve is told from any other start
    failure: it names the model, is `model_not_found`, and says a retry will not
    help; its data, the agent's own diagnostic, stays out of the message; and the
    session the command started is stopped."""
    _config(fake_agent_bin)
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "--model", "nope-model", "-C", str(tmp_path), "go", script="echo")
    assert out.returncode == 1, out
    err = _one_object(out)["error"]
    assert err["kind"] == "model_not_found" and err["retryable"] is False, out
    assert 'the agent refused model "nope-model": ' in err["message"], out
    assert "Invalid model value" not in err["message"], out
    assert _entries(_home()) == []


def test_a_native_start_refused_for_its_configuration(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A native --model no model answers to, and a model table that will not load,
    are the real matching and loading paths through the built binary: `config`, no
    retry helps, the session the command started stopped. No model is ever called."""
    _config(fake_agent_bin)
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "native", "--model", "definitely-not-a-model", "-C", str(tmp_path), "go")
    assert out.returncode == 1, out
    err = _one_object(out)["error"]
    assert err["kind"] == "config" and err["retryable"] is False, out
    assert 'unknown model "definitely-not-a-model"' in err["message"], out
    assert _entries(_home()) == []

    native = Path(os.environ["CRAZE_HOME"]) / "native"
    native.mkdir(parents=True, exist_ok=True)
    (native / "models.toml").write_text("version = [\n", encoding="utf-8")
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "native", "-C", str(tmp_path), "go")
    assert out.returncode == 1, out
    err = _one_object(out)["error"]
    assert err["kind"] == "config" and err["retryable"] is False, out
    assert "not valid TOML" in err["message"], out
    assert _entries(_home()) == []


def test_a_plan_returned_says_its_turn_ended_there(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """An ACP agent's plan under --plan: completed, its stop reason cancelled, and
    planEnded says so. A turn that ended any other way has no planEnded."""
    _config(fake_agent_bin)
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "--plan", "-C", str(tmp_path), "plan it", script="grok-plan")
    res = json.loads(out.stdout)
    assert out.returncode == 0 and res["status"] == "completed" and res["stopReason"] == "cancelled", out
    assert res["planEnded"] is True and res["plan"], res
    _stop(craze_bin, res["short"])
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", str(tmp_path), "hi")
    res = json.loads(out.stdout)
    assert out.returncode == 0 and res["stopReason"] == "end_turn" and "planEnded" not in res and "error" not in res, out
    _stop(craze_bin, res["short"])


def _long_turn_waiter(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> tuple[subprocess.Popen[bytes], int, dict]:
    """craze new --wait --json on the fake agent's turn held at its gate: the
    waiter, the gate's write end, and the host's registry entry, the turn running
    and the waiter following it. The agent at its gate says only that the host
    started the turn: its answer to the prompt can still be on its way, and a host
    lost before it arrives is `the prompt may not have reached it`, `unobserved`.
    The session file's handle, written once the host has answered the prompt, says
    the waiter has the turn."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    gate = tmp_path / "gate"
    os.mkfifo(gate)
    file = tmp_path / "session.json"
    env = os.environ.copy()
    env["CRAZE_FAKE_SCRIPT"] = "long-turn"
    env["CRAZE_FAKE_GATE"] = str(gate)
    waiter = subprocess.Popen(
        [str(craze_bin), "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "--session-file", str(file), "a long task"],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
    )
    fd = _open_gate(gate, waiter)
    deadline = time.monotonic() + WAIT
    try:
        while not (file.exists() and "handle" in json.loads(file.read_text(encoding="utf-8"))):
            assert waiter.poll() is None, ("craze new --wait exited", waiter.returncode, waiter.communicate())
            assert time.monotonic() < deadline, "the host's answer to the prompt never reached the waiter"
            time.sleep(0.02)
    except BaseException:
        # The callers' own cleanup starts only once this helper has returned,
        # so a waiter that never got its handle is ended and reaped here.
        os.close(fd)
        waiter.kill()
        waiter.communicate(timeout=WAIT)
        raise
    (entry,) = _entries(_home())
    return waiter, fd, entry


def _hosts_gone() -> None:
    deadline = time.monotonic() + WAIT
    while _entries(_home()):
        assert time.monotonic() < deadline, ("a host is still registered", _entries(_home()))
        time.sleep(0.05)


def test_a_stop_mid_turn_is_the_turns_result(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """craze stop under a running turn: its waiter reports the turn, `cancelled`,
    exit 3, stopped, saying what began it. An ACP agent reports no usage and shows
    no steps, so there is no usage and it is not called whole. craze wait afterwards
    names the reload, as it did."""
    waiter, fd, entry = _long_turn_waiter(craze_bin, fake_agent_bin, tmp_path)
    try:
        short = entry["crazeSessionId"][-8:]
        out = _craze(craze_bin, "stop", short)
        assert out.returncode == 0, out
        stdout, stderr = waiter.communicate(timeout=6 * WAIT)
        assert waiter.returncode == 3 and stderr == b"", (waiter.returncode, stdout, stderr)
        res = json.loads(stdout)
        assert res["status"] == "cancelled" and res["stopReason"] == "stopped" and res["turn"] == "turn-1", res
        err = res["error"]
        assert err["kind"] == "stopped" and err["retryable"] is False and err["detail"] == {"cause": "stop"}, res
        assert "usage" not in res and res["usageComplete"] is False, res
        assert res["toolCalls"] == 0 and res["files"] == [] and "handle" not in res, res
    finally:
        os.close(fd)
        if waiter.poll() is None:
            waiter.kill()
            waiter.communicate()
    _hosts_gone()
    record = json.loads((_home() / ".cache" / "craze" / "host-logs" / f"{entry['hostId']}.stop").read_text(encoding="utf-8"))
    assert record["cause"] == "stop" and record["turn"] == "turn-1", record
    out = _craze(craze_bin, "wait", short, "--json")
    assert out.returncode == 1 and _one_object(out)["error"]["kind"] == "stopped", out


def test_a_signal_to_the_host_says_so(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """SIGTERM to the host, not the waiter: the same result, its cause `signal`."""
    waiter, fd, entry = _long_turn_waiter(craze_bin, fake_agent_bin, tmp_path)
    try:
        os.kill(entry["pid"], signal.SIGTERM)
        stdout, stderr = waiter.communicate(timeout=6 * WAIT)
        assert waiter.returncode == 3 and stderr == b"", (waiter.returncode, stdout, stderr)
        res = json.loads(stdout)
        assert res["status"] == "cancelled" and res["stopReason"] == "stopped", res
        assert res["error"]["kind"] == "stopped" and res["error"]["detail"] == {"cause": "signal"}, res
    finally:
        os.close(fd)
        if waiter.poll() is None:
            waiter.kill()
            waiter.communicate()
    _hosts_gone()


def test_a_killed_host_is_told_from_a_stop(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """SIGKILL to the host says nothing, so its process does: `host_exited`, exit 1,
    retryable, one object with the handle, and the next craze sweeps what it left."""
    waiter, fd, entry = _long_turn_waiter(craze_bin, fake_agent_bin, tmp_path)
    try:
        os.kill(entry["pid"], signal.SIGKILL)
        stdout, stderr = waiter.communicate(timeout=6 * WAIT)
        assert waiter.returncode == 1, (waiter.returncode, stdout, stderr)
        body = json.loads(stdout)
        err = body["error"]
        assert err["kind"] == "host_exited" and err["retryable"] is True and "detail" not in err, body
        assert "its host exited" in err["message"] and body["handle"] and body["usageComplete"] is False, body
        assert "usage" not in body, body
        assert b"host_exited" not in stderr and b"its host exited" in stderr, stderr
    finally:
        os.close(fd)
        if waiter.poll() is None:
            waiter.kill()
            waiter.communicate()
    assert not (_home() / ".cache" / "craze" / "host-logs" / f"{entry['hostId']}.stop").exists(), "a killed host wrote a stop record"
    # A killed host cleans up nothing: the next read of the registry sweeps its row.
    assert _craze(craze_bin, "ps", "--json").returncode == 0
    _hosts_gone()


def _native_waiter(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path, fixture: SSEFixture) -> subprocess.Popen[bytes]:
    """craze new --wait --json on a native session over fixture."""
    _config(fake_agent_bin)
    write_native_config(Path(os.environ["CRAZE_HOME"]) / "native", fixture.base_url)
    work = tmp_path / "proj"
    work.mkdir()
    (work / "a.txt").write_text("alpha\n", encoding="utf-8")
    return subprocess.Popen(
        [str(craze_bin), "new", "--wait", "--json", "--provider", "native", "-C", str(work), "read it"],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=os.environ.copy(),
    )


def _held_step(reached: threading.Event, release: threading.Event) -> Callable[[object], Step]:
    """A scripted step that answers only once released: a model request in flight
    for as long as the test wants, reached saying it is."""

    def step(_request: object) -> Step:
        reached.set()
        release.wait(6 * WAIT)
        return answer("too late")

    return step


def _reached(reached: threading.Event, waiter: subprocess.Popen[bytes]) -> str:
    """The short id of the one host, once the turn's request is in flight."""
    deadline = time.monotonic() + 3 * WAIT
    while not reached.wait(0.05):
        assert waiter.poll() is None, ("craze new --wait exited", waiter.returncode, waiter.communicate())
        assert time.monotonic() < deadline, "the turn's request never reached the fixture"
    (entry,) = _entries(_home())
    return entry["crazeSessionId"][-8:]


def test_a_stop_during_the_first_step_has_no_usage(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A native turn stopped while its first request is out: nothing has reported,
    so no usage, and a step's spend is said to be missing."""
    reached, release = threading.Event(), threading.Event()
    with SSEFixture() as fixture:
        fixture.set_script([_held_step(reached, release)])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            short = _reached(reached, waiter)
            assert _craze(craze_bin, "stop", short).returncode == 0
            stdout, stderr = waiter.communicate(timeout=6 * WAIT)
            assert waiter.returncode == 3 and stderr == b"", (waiter.returncode, stdout, stderr)
            res = json.loads(stdout)
            assert res["status"] == "cancelled" and res["stopReason"] == "stopped", res
            assert res["error"]["detail"] == {"cause": "stop"}, res
            assert "usage" not in res and res["usageComplete"] is False and res["toolCalls"] == 0, res
        finally:
            release.set()
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
    _hosts_gone()


def test_a_stop_after_a_finished_step_has_its_usage(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A native turn stopped with its second request out: the first step's usage
    and its tool call are in the result, not the harness's zero for a cancelled
    turn, and the step in flight is said to be missing."""
    reached, release = threading.Event(), threading.Event()
    with SSEFixture() as fixture:
        fixture.set_script([call_step("read", {"filePath": "a.txt"}, usage=(40, 3)), _held_step(reached, release)])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            short = _reached(reached, waiter)
            assert _craze(craze_bin, "stop", short).returncode == 0
            stdout, stderr = waiter.communicate(timeout=6 * WAIT)
            assert waiter.returncode == 3 and stderr == b"", (waiter.returncode, stdout, stderr)
            res = json.loads(stdout)
            assert res["status"] == "cancelled" and res["stopReason"] == "stopped" and res["toolCalls"] == 1, res
            assert res["usage"]["turn"]["input"] == 40 and res["usage"]["turn"]["output"] == 3, res
            assert res["usageComplete"] is False, res
        finally:
            release.set()
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
    _hosts_gone()


def test_a_cancel_mid_step_reads_the_same(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """craze cancel mid-step: `cancelled`, exit 3, stop reason `cancelled` and no
    error, usage as a stop's, and the same word on the step left out."""
    reached, release = threading.Event(), threading.Event()
    with SSEFixture() as fixture:
        fixture.set_script([call_step("read", {"filePath": "a.txt"}, usage=(40, 3)), _held_step(reached, release)])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            short = _reached(reached, waiter)
            assert _craze(craze_bin, "cancel", short).returncode == 0
            stdout, stderr = waiter.communicate(timeout=6 * WAIT)
            assert waiter.returncode == 3 and stderr == b"", (waiter.returncode, stdout, stderr)
            res = json.loads(stdout)
            assert res["status"] == "cancelled" and res["stopReason"] == "cancelled" and "error" not in res, res
            assert res["usage"]["turn"]["input"] == 40 and res["usageComplete"] is False, res
        finally:
            release.set()
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
        _stop(craze_bin, short)


def _edits(craze_bin: Path, fake_agent_bin: Path, provider: str, workspace: Path, script: str) -> dict:
    """A waiting turn of the fake agent's script, as provider, in workspace."""
    _config(fake_agent_bin)
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", provider, "-C", str(workspace), "go", script=script)
    assert out.returncode == 0, out
    res = json.loads(out.stdout)
    _stop(craze_bin, res["short"])
    return res


@pytest.mark.parametrize("through_a_symlink", [False, True])
def test_files_from_a_turn_spelt_every_way(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path, through_a_symlink: bool) -> None:
    """Every way a call ends and a path is spelled, through the binary, on grok's
    edit tools (the fake's edit-paths): only what completed, spelled from the
    workspace, with -C itself a symlink; a file: URI decoded, any other left out,
    a name kept whole, a call's second path kept, and one call's paths cut at 64.

    The expectation, call by call (internal/agent/edited.go): made completes, so
    made.txt; failed and cancelled end otherwise and unfinished never ends, so
    none of theirs; ran is run_terminal_command, not an edit tool; relative is
    rel/one.txt from the workspace; real names the workspace's resolved path, so
    real.txt; deleted keeps its missing directories; again.txt is listed once,
    by the call that completed; two-paths names two-from.txt and two-to.txt;
    uri.txt from its file: URI, the https: one dropped; the zero-width name
    whole; ../escaped.txt and the sibling directory are outside; and many
    names 70 paths, of which one call's stamp keeps editedPathsCap (64) and
    says it was cut."""
    root = tmp_path.resolve()
    real = root / "w"
    real.mkdir()
    workspace = real
    if through_a_symlink:
        workspace = root / "link"
        workspace.symlink_to(real)
    res = _edits(craze_bin, fake_agent_bin, "grok", workspace, "edit-paths")
    many = [f"many/{i:02d}.txt" for i in range(64)]
    assert res["files"] == [
        "made.txt",
        "rel/one.txt",
        "real.txt",
        "gone/dir/deleted.txt",
        "again.txt",
        "two-from.txt",
        "two-to.txt",
        "uri.txt",
        "zero\u200bwidth.txt",
        *many,
    ], res["files"]
    assert res["outsideFiles"] == [str(root / "escaped.txt"), f"{workspace}-sibling/x.txt"], res
    assert res["filesTruncated"] is True, res
    assert "planFile" not in res, res


def test_files_from_a_grok_turn(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """grok's edit tools by name, whatever kind they say. The plan file is
    the one under the session id the agent gave, which is not craze's, and it is in
    neither list; another session's plan.md and a worktree's are files like others."""
    workspace = tmp_path.resolve() / "w"
    workspace.mkdir()
    res = _edits(craze_bin, fake_agent_bin, "grok", workspace, "grok-edits")
    assert res["session"] != "fake-session-1", res
    sessions = Path(os.environ["HOME"]).resolve() / ".grok" / "sessions" / quote(str(workspace), safe="")
    assert res["planFile"] == str(sessions / "fake-session-1" / "plan.md"), res
    assert res["files"] == ["plan.md", "made.txt", "written.txt"], res
    assert res["outsideFiles"] == [str(sessions / "another-session" / "plan.md")], res
    assert "filesTruncated" not in res, res


def test_files_absent_and_the_plain_footer(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A turn with no edit: files is [] and the keys beside it are absent. Plain
    output's footer says all three when there are some."""
    workspace = tmp_path.resolve() / "w"
    workspace.mkdir()
    res = _edits(craze_bin, fake_agent_bin, "grok", workspace, "echo")
    assert res["files"] == [], res
    assert not {"outsideFiles", "planFile", "filesTruncated"} & res.keys(), res
    out = _craze(craze_bin, "new", "--wait", "--provider", "grok", "-C", str(workspace), "go", script="grok-edits")
    assert out.returncode == 0, out
    text = out.stdout.decode()
    assert "\nfiles: plan.md, made.txt, written.txt\n" in text, text
    assert "\noutside the workspace: " in text and "another-session/plan.md\n" in text, text
    assert "fake-session-1/plan.md\n" in text and "\nplan file: " in text, text
    _stop(craze_bin, re.search(r"^session (\S+) ·", text, re.M).group(1))


def test_files_from_a_native_turn(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A native turn in plan mode: the refused edit is not listed, the plan file is
    planFile, and a shell's write is never in files, the rule the docs state. A turn
    in agent mode lists its edit, and not one whose old text did not match."""
    _config(fake_agent_bin)
    workspace = tmp_path.resolve() / "w"
    workspace.mkdir()
    (workspace / "notes.txt").write_text("alpha\n", encoding="utf-8")
    craze_home = Path(os.environ["CRAZE_HOME"])
    with SSEFixture() as fixture:
        write_native_config(craze_home / "native", fixture.base_url)
        plans: list[str] = []

        def write_the_plan(request) -> Step:
            plans.append(plan_path_in(request))
            return call_step("write", {"filePath": plans[0], "content": "# The plan\n"})

        fixture.set_script(
            [
                call_step("write", {"filePath": "refused.txt", "content": "x"}),
                call_step("bash", {"command": "echo x > shell.txt"}),
                write_the_plan,
                call_step("exit_plan_mode", {}),
            ]
        )
        out = _craze(craze_bin, "new", "--wait", "--json", "--plan", "--provider", "native", "-C", str(workspace), "plan it")
        assert out.returncode == 0, out
        res = json.loads(out.stdout)
        assert (workspace / "shell.txt").exists() and not (workspace / "refused.txt").exists(), res
        assert res["files"] == [] and "outsideFiles" not in res, res
        assert res["planFile"] == str(Path(plans[0]).resolve()), res
        _stop(craze_bin, res["short"])

        fixture.set_script(
            [
                call_step("edit", {"filePath": "notes.txt", "oldString": "not there", "newString": "x"}),
                call_step("edit", {"filePath": "notes.txt", "oldString": "alpha", "newString": "beta"}),
                call_step("write", {"filePath": str(workspace.parent / "o.txt"), "content": "x"}),
                answer("done"),
            ]
        )
        out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "native", "-C", str(workspace), "edit it")
        assert out.returncode == 0, out
        res = json.loads(out.stdout)
        assert res["files"] == ["notes.txt"], res
        assert res["outsideFiles"] == [str(workspace.parent / "o.txt")] and "planFile" not in res, res
        _stop(craze_bin, res["short"])


# --- What a dead host's shell commands come to -------------------------------
#
# A native shell command leads a session of its own, so a SIGKILLed host takes none
# of its commands with it. Each is a real process here, a shell and a child of the
# shell, told apart from anything else by a marker: a leak fails on the marker, and
# whatever a failure leaves is killed by its pid, checked by that marker first.


def _command(name: str, seconds: int) -> tuple[str, str, str]:
    """A shell command that writes its shell's pid and its child's to name.leader and
    name.child and waits; with the markers of each, the child's a sleep's arguments."""
    leader, child = f"craze-reap-{name}-leader", f"sleep {seconds}"
    return f"{child} & echo $! > {name}.child; echo $$ > {name}.leader; wait  # {leader}", leader, child


def _pids_of(work: Path, name: str, proc: subprocess.Popen[bytes] | None = None) -> tuple[int, int]:
    """The shell's and the child's pid, once both have been written."""
    deadline = time.monotonic() + 3 * WAIT
    pids: list[int] = []
    for part in ("leader", "child"):
        path = work / f"{name}.{part}"
        while True:
            text = path.read_text(encoding="utf-8") if path.exists() else ""
            if text.endswith("\n") and text.strip().isdigit():
                pids.append(int(text))
                break
            assert time.monotonic() < deadline, f"the command never wrote {path.name}"
            assert proc is None or proc.poll() is None, ("craze exited before the command ran", proc.communicate())
            time.sleep(0.02)
    return pids[0], pids[1]


def _kill_marked(*procs: tuple[int, str]) -> list[str]:
    """Kill each (pid, marker) still running as itself: what a failed case left."""
    left = []
    for pid, marker in procs:
        if alive(pid, marker):
            left.append(f"{marker} ({pid})")
            try:
                os.kill(pid, signal.SIGKILL)
            except OSError:
                pass
    return left


def _record(host_id: str) -> Path:
    return _home() / ".cache" / "craze" / "host-logs" / f"{host_id}.pgids"


def _exited(pid: int) -> bool:
    """Whether pid has exited with every thread of its own: reaped, or a zombie alone
    in its thread group. A SIGKILLed host's first thread can be a zombie while the
    others are still on their way out, holding its files and the registry lock with
    them, and until the lock is let go every craze lists the host as live."""
    if pid_alive(pid):
        return False
    try:
        threads = Path(f"/proc/{pid}/stat").read_bytes().decode("utf-8", "replace").rsplit(")", 1)[1].split()[17]
    except (OSError, IndexError):
        return True  # reaped; or no /proc (macOS), where pid_alive waits for the reap
    return threads == "1"


def test_a_waiter_reaps_its_killed_hosts_commands(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """The host SIGKILLed under a running shell command: by the time its waiter has
    reported host_exited, the shell and the shell's child have been signalled and the
    record has gone. No other craze runs here."""
    command, leader_marker, child_marker = _command("fg", 7301)
    leader = child = 0
    with SSEFixture() as fixture:
        fixture.set_script([call_step("bash", {"command": command, "timeout": 600000})])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            leader, child = _pids_of(tmp_path / "proj", "fg", waiter)
            assert until_alive(child, child_marker) and alive(leader, leader_marker)
            (entry,) = _entries(_home())
            lines = _record(entry["hostId"]).read_text(encoding="utf-8").splitlines()
            assert [line.split()[:1] for line in lines] == [[str(leader)]] and lines[0].split()[2] == "shell", lines
            os.kill(entry["pid"], signal.SIGKILL)
            stdout, stderr = waiter.communicate(timeout=6 * WAIT)
            assert waiter.returncode == 1 and json.loads(stdout)["error"]["kind"] == "host_exited", (stdout, stderr)
            assert not _record(entry["hostId"]).exists(), "the waiter left the record"
            gone(leader, leader_marker)
            gone(child, child_marker)
        finally:
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def test_a_waiter_reaps_a_host_killed_while_it_stopped(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A host that has begun to stop, its stop record written, SIGKILLed before its
    teardown has ended its command: the waiter's report is the stop's, cancelled, exit
    3, and the host's death has its command ended all the same, with no other craze.
    The record is written here, as the host writes it, to hold the kill to that moment."""
    command, leader_marker, child_marker = _command("fg", 7309)
    leader = child = 0
    with SSEFixture() as fixture:
        fixture.set_script([call_step("bash", {"command": command, "timeout": 600000})])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            leader, child = _pids_of(tmp_path / "proj", "fg", waiter)
            assert until_alive(child, child_marker) and alive(leader, leader_marker)
            (entry,) = _entries(_home())
            stop = _record(entry["hostId"]).with_suffix(".stop")
            stop.write_text(
                json.dumps({"cause": "stop", "turn": "turn-1", "at": "2026-01-01T00:00:00Z", "pid": entry["pid"], "pidStart": entry["pidStart"]}),
                encoding="utf-8",
            )
            os.kill(entry["pid"], signal.SIGKILL)
            stdout, stderr = waiter.communicate(timeout=6 * WAIT)
            res = json.loads(stdout)
            assert waiter.returncode == 3 and res["status"] == "cancelled" and res["stopReason"] == "stopped", (stdout, stderr)
            assert res["error"]["detail"]["cause"] == "stop", res
            assert not _record(entry["hostId"]).exists(), "the waiter left the record"
            gone(leader, leader_marker)
            gone(child, child_marker)
            # The record said enough that the waiter read no registry: the next look
            # sweeps the killed host's entry.
            assert _craze(craze_bin, "ps", "--json").returncode == 0
        finally:
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def test_the_next_craze_reaps_a_killed_hosts_commands(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """No waiter attached: the commands run on with their host gone, until the next
    craze that reads the registry, which signals them and removes the record, and
    answers as if nothing had happened."""
    command, leader_marker, child_marker = _command("fg", 7302)
    leader = child = 0
    with SSEFixture() as fixture:
        fixture.set_script([call_step("bash", {"command": command, "timeout": 600000})])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            leader, child = _pids_of(tmp_path / "proj", "fg", waiter)
            assert until_alive(child, child_marker)
            (entry,) = _entries(_home())
            waiter.kill()
            waiter.communicate()
            os.kill(entry["pid"], signal.SIGKILL)
            # The host's gone, and nothing has looked: its commands are running.
            deadline = time.monotonic() + WAIT
            while not _exited(entry["pid"]):
                assert time.monotonic() < deadline, "the SIGKILLed host is still there"
                time.sleep(0.02)
            assert alive(leader, leader_marker) and alive(child, child_marker), "a command went with its host"
            assert _record(entry["hostId"]).exists()
            out = _craze(craze_bin, "ps", "--json")
            assert out.returncode == 0 and out.stderr == b"", out
            assert json.loads(out.stdout)["sessions"] == [], out
            assert not _record(entry["hostId"]).exists(), "ps left the record"
            gone(leader, leader_marker)
            gone(child, child_marker)
        finally:
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def test_the_next_craze_finds_a_group_whose_shell_has_exited(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """The shell exits after its host was killed, leaving a child running in its group
    with nothing at the number to name it: the next craze finds it by scanning for the
    group, knows it for a command's by what its environment carries, and ends it."""
    command, leader_marker, child_marker = _command("fg", 7306)
    # The shell stays until the test lets it go, not until its child ends.
    command = "mkfifo gate; " + command.replace("; wait  #", "; read line < gate  #")
    leader = child = 0
    with SSEFixture() as fixture:
        fixture.set_script([call_step("bash", {"command": command, "timeout": 600000})])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            leader, child = _pids_of(tmp_path / "proj", "fg", waiter)
            assert until_alive(child, child_marker)
            (entry,) = _entries(_home())
            waiter.kill()
            waiter.communicate()
            os.kill(entry["pid"], signal.SIGKILL)
            deadline = time.monotonic() + WAIT
            while not _exited(entry["pid"]):
                assert time.monotonic() < deadline, "the SIGKILLed host is still there"
                time.sleep(0.02)
            fd = os.open(tmp_path / "proj" / "gate", os.O_WRONLY)
            os.write(fd, b"go\n")
            os.close(fd)
            gone(leader, leader_marker)
            assert alive(child, child_marker), "the child went with its shell"
            assert _craze(craze_bin, "ps", "--json").returncode == 0
            gone(child, child_marker)
            assert not _record(entry["hostId"]).exists(), "ps left the record"
        finally:
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def _a_dead_hosts_stubborn_command(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path, fixture: SSEFixture, seconds: int) -> tuple[dict, int, int, str, str]:
    """A native host SIGKILLed, no waiter, leaving a command that ignores SIGTERM: its
    entry, the command's two pids and their markers."""
    command, leader_marker, child_marker = _command("fg", seconds)
    fixture.set_script([call_step("bash", {"command": "trap '' TERM; " + command, "timeout": 600000})])
    waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
    try:
        leader, child = _pids_of(tmp_path / "proj", "fg", waiter)
        assert until_alive(child, child_marker)
        entry = next(e for e in _entries(_home()) if Path(e["workspace"]).resolve() == (tmp_path / "proj").resolve())
    finally:
        waiter.kill()
        waiter.communicate()
    os.kill(entry["pid"], signal.SIGKILL)
    deadline = time.monotonic() + WAIT
    while not _exited(entry["pid"]):
        assert time.monotonic() < deadline, "the SIGKILLed host is still there"
        time.sleep(0.02)
    return entry, leader, child, leader_marker, child_marker


def test_a_signal_during_the_join_keeps_the_commands_exit_code(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A waiter prints a failed turn's result, exit 3, and stays for its sweep of an
    unrelated dead host's stubborn command. A SIGTERM then ends it with that 3, one
    object on stdout, not by the signal."""
    _config(fake_agent_bin)
    work = tmp_path / "w"
    work.mkdir()
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "go", script="turnfail")
    assert out.returncode == 3, out
    short = json.loads(out.stdout)["short"]
    leader = child = 0
    leader_marker = child_marker = "never"
    with SSEFixture() as fixture:
        try:
            dead, leader, child, leader_marker, child_marker = _a_dead_hosts_stubborn_command(craze_bin, fake_agent_bin, tmp_path, fixture, 7308)
            proc = subprocess.Popen(
                [str(craze_bin), "wait", short, "--json"],
                stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=os.environ.copy(),
            )
            assert proc.stdout is not None
            line = proc.stdout.readline()
            assert json.loads(line)["status"] == "failed", line
            # Past the command's own handlers, which end as it returns, and into the join:
            # the sweep's grace has most of its 2 s to run.
            time.sleep(0.2)
            assert proc.poll() is None, "the wait did not stay for its sweep"
            proc.send_signal(signal.SIGTERM)
            rest, _ = proc.communicate(timeout=6 * WAIT)
            assert proc.returncode == 3 and rest == b"", (proc.returncode, rest)
            # Cut short: no SIGKILL went, and the record stays for the next craze.
            assert _record(dead["hostId"]).exists(), "the sweep finished before the signal"
            assert alive(leader, leader_marker), "the stubborn command had its SIGKILL"
            assert _craze(craze_bin, "ps", "--json").returncode == 0
            gone(leader, leader_marker)
            gone(child, child_marker)
            assert not _record(dead["hostId"]).exists(), "the next craze left the record"
        finally:
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left
    _stop(craze_bin, short)


def test_a_short_command_writes_its_output_then_stays_for_the_sigkill(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A dead host's command that ignores SIGTERM: `ps` writes its answer as it arrives,
    with the process still there and the grace well short of its end, and is still there
    to send the SIGKILL before it exits. The sweep started beside the command, so the
    answer does not wait for it."""
    leader = child = 0
    leader_marker = child_marker = "never"
    with SSEFixture() as fixture:
        try:
            entry, leader, child, leader_marker, child_marker = _a_dead_hosts_stubborn_command(craze_bin, fake_agent_bin, tmp_path, fixture, 7307)
            began = time.monotonic()
            proc = subprocess.Popen(
                [str(craze_bin), "ps", "--json"],
                stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=os.environ.copy(),
            )
            assert proc.stdout is not None
            line = proc.stdout.readline()
            took = time.monotonic() - began
            assert json.loads(line)["sessions"] == [], line
            assert proc.poll() is None, "ps had exited by the time its answer was read"
            assert took < 1.0, f"the answer took {took:.2f}s, waiting on the sweep's 2 s grace"
            proc.communicate(timeout=6 * WAIT)
            assert proc.returncode == 0
            # Its exit is the postcondition: both went at the SIGKILL, and the record is gone.
            gone(leader, leader_marker)
            gone(child, child_marker)
            assert not _record(entry["hostId"]).exists(), "ps left the record"
        finally:
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def test_no_craze_a_native_command_runs_inherits_its_hosts_mark(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A native command has its host's mark; what that command runs that is not craze
    inherits it. A craze it runs clears it before anything else, so neither a hub and
    the host it starts, nor a `craze prompt`, nor any agent or agent's child of theirs
    carries the first host's mark."""
    dumps = tmp_path / "dumps"
    dumps.mkdir()
    # The agent, as craze runs it: its environment written down, by a child of its own.
    wrapper = tmp_path / "agent.sh"
    wrapper.write_text(f'#!/bin/sh\nsh -c \'env > "{dumps}/agent.$$"\'\nexec "{fake_agent_bin}" "$@"\n', encoding="utf-8")
    wrapper.chmod(0o755)
    inner = tmp_path / "inner"
    inner.mkdir()
    command = (
        f'env > own.env; sh -c \'env > child.env\'; '
        f'"{craze_bin}" new --json --provider grok -C "{inner}" nested > new.json 2> new.err; '
        f'"{craze_bin}" prompt --provider grok --workspace "{inner}" nested > prompt.out 2>&1'
    )
    with SSEFixture() as fixture:
        fixture.set_script([call_step("bash", {"command": command, "timeout": 60000}), answer("done")])
        waiter = _native_waiter(craze_bin, wrapper, tmp_path, fixture)
        stdout, stderr = waiter.communicate(timeout=6 * WAIT)
        assert waiter.returncode == 0, (waiter.returncode, stdout, stderr)
    work = tmp_path / "proj"
    outer = json.loads(stdout)
    (entry,) = [e for e in _entries(_home()) if e["crazeSessionId"] == outer["session"]]
    mark = f"CRAZE_HOST_ID={entry['hostId']}"
    # The control: the mark is there to inherit.
    assert mark in (work / "own.env").read_text(encoding="utf-8").splitlines()
    assert mark in (work / "child.env").read_text(encoding="utf-8").splitlines()
    assert (work / "new.json").read_text(encoding="utf-8"), (work / "new.err").read_text(encoding="utf-8")
    deadline = time.monotonic() + 3 * WAIT
    while len(list(dumps.iterdir())) < 2:
        assert time.monotonic() < deadline, ("no agent ran twice", (work / "new.err").read_text(encoding="utf-8"), (work / "prompt.out").read_text(encoding="utf-8"))
        time.sleep(0.05)
    for dump in dumps.iterdir():
        assert "CRAZE_HOST_ID=" not in dump.read_text(encoding="utf-8"), dump
    # Every hub, host and agent still running, the first host and all it led to.
    for pid in marker_pids():
        env = _environ(pid)
        assert env is None or not any(e.startswith(b"CRAZE_HOST_ID=") for e in env), (pid, _argv(pid))


def test_a_healthy_hosts_commands_are_left_alone_and_a_stop_leaves_no_record(
    craze_bin: Path, fake_agent_bin: Path, tmp_path: Path
) -> None:
    """A sweep on the way into every craze keeps off a running host: its command runs
    on through `ps`, `wait` and a bad `stop`. A clean stop then ends it, as a stop
    always has, and leaves no record."""
    command, leader_marker, child_marker = _command("fg", 7303)
    leader = child = 0
    with SSEFixture() as fixture:
        fixture.set_script([call_step("bash", {"command": command, "timeout": 600000})])
        waiter = _native_waiter(craze_bin, fake_agent_bin, tmp_path, fixture)
        try:
            leader, child = _pids_of(tmp_path / "proj", "fg", waiter)
            assert until_alive(child, child_marker)
            (entry,) = _entries(_home())
            short = entry["crazeSessionId"][-8:]
            assert _craze(craze_bin, "ps", "--json").returncode == 0
            assert _craze(craze_bin, "stop", "nosuchid").returncode != 0
            assert _craze(craze_bin, "wait", short, "--timeout", "1s", "--json").returncode == 5
            assert alive(leader, leader_marker) and alive(child, child_marker), "a sweep touched a running host's command"
            assert _record(entry["hostId"]).exists(), "a sweep removed a running host's record"
            _stop(craze_bin, short)
            waiter.communicate(timeout=6 * WAIT)
            gone(leader, leader_marker)
            gone(child, child_marker)
            assert not _record(entry["hostId"]).exists(), "a clean stop left its record"
        finally:
            if waiter.poll() is None:
                waiter.kill()
                waiter.communicate()
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def _background_job(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path, fixture: SSEFixture, seconds: int) -> tuple[dict, int, int, str, str]:
    """A plain craze new's interactive session, with a native background job running
    after its turn has ended: its host's entry, the job's two pids and their markers."""
    _config(fake_agent_bin)
    write_native_config(Path(os.environ["CRAZE_HOME"]) / "native", fixture.base_url)
    work = tmp_path / "proj"
    work.mkdir()
    command, leader_marker, child_marker = _command("job", seconds)
    fixture.set_script([call_step("bash", {"command": command, "run_in_background": True}), answer("started it")])
    out = _craze(craze_bin, "new", "--json", "--provider", "native", "-C", str(work), "start it")
    assert out.returncode == 0, out
    leader, child = _pids_of(work, "job")
    assert until_alive(child, child_marker) and alive(leader, leader_marker)
    (entry,) = _entries(_home())
    return entry, leader, child, leader_marker, child_marker


def test_a_killed_hosts_background_job_is_reaped(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A background job outlives its turn, so it has nothing but the record: its group
    goes once the host has been killed, and the next craze finds nothing left to do."""
    leader = child = 0
    leader_marker = child_marker = "never"
    with SSEFixture() as fixture:
        try:
            entry, leader, child, leader_marker, child_marker = _background_job(craze_bin, fake_agent_bin, tmp_path, fixture, 7304)
            os.kill(entry["pid"], signal.SIGKILL)
            # A SIGKILL takes effect in its own time: the next craze must find the host
            # dead by its process, which is what its sweep goes by.
            deadline = time.monotonic() + WAIT
            while pid_alive(entry["pid"]):
                assert time.monotonic() < deadline, "the SIGKILLed host is still there"
                time.sleep(0.02)
            out = _craze(craze_bin, "ps", "--json")
            assert out.returncode == 0, out
            gone(leader, leader_marker)
            gone(child, child_marker)
            deadline = time.monotonic() + WAIT
            while _record(entry["hostId"]).exists():
                assert time.monotonic() < deadline, "the record was left"
                time.sleep(0.02)
            # Its registry entry goes by its lock, which is let go as the host's last
            # thread exits, a moment after its process can read as dead: a later craze
            # sweeps it if that one came too soon.
            deadline = time.monotonic() + WAIT
            while any(e["hostId"] == entry["hostId"] for e in _entries(_home())):
                assert time.monotonic() < deadline, ("no craze swept the dead host's entry", out)
                time.sleep(0.05)
                out = _craze(craze_bin, "ps", "--json")
                assert out.returncode == 0, out
        finally:
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


def test_a_clean_stop_ends_a_background_job_and_its_record(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A job left running at a clean stop is ended by it, as it always has been, and
    the host's record goes with it."""
    leader = child = 0
    leader_marker = child_marker = "never"
    with SSEFixture() as fixture:
        try:
            entry, leader, child, leader_marker, child_marker = _background_job(craze_bin, fake_agent_bin, tmp_path, fixture, 7305)
            assert _record(entry["hostId"]).exists()
            _stop(craze_bin, entry["crazeSessionId"][-8:])
            gone(leader, leader_marker)
            gone(child, child_marker)
            assert not _record(entry["hostId"]).exists(), "a clean stop left its record"
        finally:
            left = _kill_marked((leader, leader_marker), (child, child_marker))
    assert not left, left


# ------------------------------------------------- the detached waiter (#111)
#
# A program driving craze on another machine (Nocturn, through a shed VM's
# exec) runs each round's waiter in a session of its own, no terminal, stdin
# /dev/null, its result and exit code written to files it reads later
# (cli.md, "A waiter run detached"). These cases run it that way:
# start_new_session is setsid(2) -- macOS has no setsid binary -- and the exit
# code comes from the file, not from the process.

_ROUND = '"$0" "$@" >"$R/result.json" 2>"$R/stderr"; echo $? >"$R/exit"'


def _detached(craze_bin: Path, rdir: Path, *argv: str, script: str = "echo", env: dict[str, str] | None = None) -> subprocess.Popen[bytes]:
    """craze argv run as a detached round: in a session of its own, no
    terminal, stdin /dev/null, its stdout to rdir/result.json, its stderr to
    rdir/stderr and its exit code to rdir/exit once it exits."""
    rdir.mkdir(parents=True, exist_ok=True)
    child = {**os.environ, "CRAZE_FAKE_SCRIPT": script, "R": str(rdir), **(env or {})}
    return subprocess.Popen(
        ["sh", "-c", _ROUND, str(craze_bin), *argv],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        start_new_session=True,
        env=child,
    )


def _round_done(proc: subprocess.Popen[bytes], rdir: Path, bound: float = 6 * WAIT) -> tuple[int, dict]:
    """The round's exit code and result, read from its files once the exit
    file is whole, within bound: one object on one line, nothing on stderr."""
    deadline = time.monotonic() + bound
    exit_file = rdir / "exit"
    while not (exit_file.exists() and exit_file.read_text(encoding="utf-8").endswith("\n")):
        assert time.monotonic() < deadline, ("the detached round never wrote its exit", (rdir / "stderr").read_bytes() if (rdir / "stderr").exists() else b"")
        time.sleep(0.05)
    proc.wait(timeout=WAIT)
    stdout = (rdir / "result.json").read_bytes()
    assert stdout.count(b"\n") == 1 and stdout.endswith(b"}\n"), stdout[:400]
    assert (rdir / "stderr").read_bytes() == b"", (rdir / "stderr").read_bytes()
    return int(exit_file.read_text(encoding="utf-8")), json.loads(stdout)


def _unattended_config(fake_agent_bin: Path, idle: str) -> None:
    """_config with host_idle_exit_unattended at idle."""
    _config(fake_agent_bin)
    config = Path(os.environ["CRAZE_HOME"]) / "config.toml"
    config.write_text(config.read_text(encoding="utf-8").replace(f'host_idle_exit_unattended = "{TEST_HOST_IDLE_EXIT}"', f'host_idle_exit_unattended = "{idle}"'), encoding="utf-8")


def _big(path: Path, head: str, size: int) -> str:
    """A prompt file of size bytes, head first, and the prompt it holds."""
    text = head + " " + "x" * (size - len(head) - 1)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")
    return text


def _stop_json(craze_bin: Path, short: str) -> None:
    """craze stop --json: exit 0, stopped or already_ended, and no host left."""
    out = _craze(craze_bin, "stop", short, "--json")
    assert out.returncode == 0 and _one_object(out)["result"] in ("stopped", "already_ended"), out
    _hosts_gone()


def test_a_detached_waiter_runs_rounds_over_an_idled_out_host(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """The shape a program drives craze in: round 0, a 40 KiB --prompt-file
    (over the old 32 KiB bound) to a detached craze new --wait, completes; its
    host idles out at once (host_idle_exit_unattended "0"); round 1, another
    40 KiB to a detached craze send --wait, loads the session again and
    completes there; craze stop --json ends it."""
    _unattended_config(fake_agent_bin, "0")
    work = tmp_path / "proj"
    work.mkdir()

    r0 = tmp_path / "r0"
    prompt = _big(r0 / "prompt.md", "round zero", 40 << 10)
    proc = _detached(craze_bin, r0, "new", "--wait", "--json", "--provider", "grok", "-C", str(work),
                     "--session-file", str(r0 / "session.json"), "--prompt-file", str(r0 / "prompt.md"), "--remove-prompt-file")
    code, res = _round_done(proc, r0)
    assert code == 0 and res["status"] == "completed" and res["message"] == "echo: " + prompt, (code, {k: v for k, v in res.items() if k != "message"})
    assert not (r0 / "prompt.md").exists()
    ident = json.loads((r0 / "session.json").read_text(encoding="utf-8"))
    assert ident["session"] == res["session"] and ident["short"] == res["short"] and ident["handle"], ident
    session, short = res["session"], res["short"]
    _hosts_gone()

    r1 = tmp_path / "r1"
    prompt = _big(r1 / "prompt.md", "round one", 40 << 10)
    proc = _detached(craze_bin, r1, "send", short, "--wait", "--json", "--session-file", str(r1 / "session.json"),
                     "--prompt-file", str(r1 / "prompt.md"), script="load")
    code, res = _round_done(proc, r1)
    assert code == 0 and res["status"] == "completed" and res["session"] == session, (code, {k: v for k, v in res.items() if k != "message"})
    assert res["message"] == "echo: " + prompt
    assert json.loads((r1 / "session.json").read_text(encoding="utf-8"))["session"] == session
    _stop_json(craze_bin, short)


def _detached_long_round(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> tuple[subprocess.Popen[bytes], Path, int, str]:
    """Round 0 detached on the fake agent's turn held at its gate: the round,
    its directory, the gate's write end, and the session's short id."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    gate = tmp_path / "gate"
    os.mkfifo(gate)
    r0 = tmp_path / "r0"
    proc = _detached(craze_bin, r0, "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "--session-file", str(r0 / "session.json"),
                     "a long task", script="long-turn", env={"CRAZE_FAKE_GATE": str(gate)})
    fd = _open_gate(gate, proc)
    return proc, r0, fd, json.loads((r0 / "session.json").read_text(encoding="utf-8"))["short"]


def test_a_detached_round_is_cancelled_and_stopped(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """craze cancel ends a detached round -- nothing signals the waiter -- and
    the round writes cancelled, exit 3; the session goes on until craze stop."""
    proc, r0, fd, short = _detached_long_round(craze_bin, fake_agent_bin, tmp_path)
    try:
        out = _craze(craze_bin, "cancel", short, "--json")
        assert out.returncode == 0 and _one_object(out)["result"] == "cancelled" and _one_object(out)["turn"] == "turn-1", out
        code, res = _round_done(proc, r0)
        assert code == 3 and res["status"] == "cancelled" and res["stopReason"] == "cancelled" and "error" not in res, (code, res)
        assert [e["crazeSessionId"][-8:] for e in _entries(_home())] == [short]
    finally:
        os.close(fd)
        if proc.poll() is None:
            proc.kill()
            proc.wait()
    _stop_json(craze_bin, short)


def test_a_detached_send_round_is_read_then_cancelled(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A later round as a program drives it: round 0 completes, round 1 is a
    detached craze send --wait with a 40 KiB --prompt-file that the fake agent
    holds (sigint-hold holds every turn after the first). Plain craze wait
    --timeout reads it running, exit 5, without owning it: the round is still
    running after. craze cancel ends it, and round 1 writes cancelled, exit 3,
    for its own turn."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    r0 = tmp_path / "r0"
    proc = _detached(craze_bin, r0, "new", "--wait", "--json", "--provider", "grok", "-C", str(work),
                     "--session-file", str(r0 / "session.json"), "round zero", script="sigint-hold")
    code, res = _round_done(proc, r0)
    assert code == 0 and res["status"] == "completed", (code, res)
    short = res["short"]

    r1 = tmp_path / "r1"
    _big(r1 / "prompt.md", "round one", 40 << 10)
    proc = _detached(craze_bin, r1, "send", short, "--wait", "--json", "--session-file", str(r1 / "session.json"),
                     "--prompt-file", str(r1 / "prompt.md"), "--remove-prompt-file", script="sigint-hold")
    try:
        deadline = time.monotonic() + WAIT
        while True:
            out = _craze(craze_bin, "wait", short, "--timeout", "1s", "--json", script="sigint-hold")
            if _one_object(out).get("status") == "running":
                break
            assert time.monotonic() < deadline, ("round 1's turn never ran", out)
        res = _one_object(out)
        assert out.returncode == 5 and res["turn"] == "turn-2", out
        assert proc.poll() is None and not (r1 / "exit").exists()

        out = _craze(craze_bin, "cancel", short, "--json", script="sigint-hold")
        assert out.returncode == 0 and _one_object(out)["result"] == "cancelled" and _one_object(out)["turn"] == "turn-2", out
        code, res = _round_done(proc, r1)
        assert code == 3 and res["status"] == "cancelled" and res["turn"] == "turn-2" and "error" not in res, (code, res)
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
    _stop_json(craze_bin, short)


def test_a_big_prompt_to_a_busy_session_is_refused_with_words(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A 40 KiB craze send to a session running a turn would have to wait in
    the queue, whose rows are 32 KiB at most: refused, exit 1, kind prompt, in
    words naming the queue, with --wait or without -- and nothing queued, so a
    1 KiB prompt after it is the queue's first row."""
    proc, r0, fd, short = _detached_long_round(craze_bin, fake_agent_bin, tmp_path)
    try:
        big = tmp_path / "big.md"
        _big(big, "too big to wait", 40 << 10)
        for wait in ([], ["--wait"]):
            out = _craze(craze_bin, "send", short, "--json", *wait, "--prompt-file", str(big), script="long-turn")
            err = _one_object(out)["error"]
            assert out.returncode == 1 and err["kind"] == "prompt" and err["retryable"] is False, out
            assert "over 32 KiB, the most a prompt can wait in the session's queue, and the session was busy" in err["message"], out
            assert out.stderr.decode().rstrip("\n").endswith(err["message"]), out
        out = _craze(craze_bin, "send", short, "--json", "s" * (1 << 10), script="long-turn")
        res = _one_object(out)
        assert out.returncode == 0 and res["status"] == "queued" and res["row"] == "q-1" and res["position"] == 1, out
        assert proc.poll() is None and not (r0 / "exit").exists()
    finally:
        os.close(fd)
    _stop_json(craze_bin, short)
    code, res = _round_done(proc, r0)
    assert code == 3 and res["status"] == "cancelled" and res["stopReason"] == "stopped", (code, res)


def test_the_prompt_bound_is_512_kib(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """Issue #111's repro -- a plan review of about 53 KB through craze new
    --wait --plan --prompt-file -- is taken; so is a prompt of exactly 512 KiB
    once its surrounding whitespace is gone; one byte more is a usage error,
    exit 2, kind prompt, and nothing is started."""
    _config(fake_agent_bin)
    work = tmp_path / "proj"
    work.mkdir()
    review = tmp_path / "panel-prompt.md"
    text = _big(review, "review this plan", 53_000)
    out = _craze(craze_bin, "new", "--wait", "--json", "--plan", "--provider", "grok", "-C", str(work), "--prompt-file", str(review))
    res = _one_object(out)
    assert out.returncode == 0 and res["status"] == "completed" and res["message"] == "echo: " + text, (out.returncode, out.stderr)
    _stop_json(craze_bin, res["short"])

    most = tmp_path / "most.md"
    text = _big(most, "the most", 512 << 10)
    most.write_text("\n" + text + "\n", encoding="utf-8")
    out = _craze(craze_bin, "new", "--wait", "--json", "--provider", "grok", "-C", str(work), "--prompt-file", str(most))
    res = _one_object(out)
    assert out.returncode == 0 and res["status"] == "completed" and res["message"] == "echo: " + text, (out.returncode, out.stderr)
    _stop_json(craze_bin, res["short"])

    over = tmp_path / "over.md"
    _big(over, "one too many", (512 << 10) + 1)
    for args in (["new", "--wait", "--json", "--provider", "grok", "-C", str(work)], ["send", "abcd1234", "--json"]):
        out = _craze(craze_bin, *args, "--prompt-file", str(over))
        _usage_object(out, "prompt")
        assert b"the prompt is over 512 KiB" in out.stderr, out
    assert _entries(_home()) == []


def test_native_usage_survives_a_reload(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A native session's usage.session counts the whole session across a
    reload: round 0 (a 53 KB prompt) detached, its host idled out, round 1
    through a reloading craze send. Each round reports its own turn's usage,
    and round 1's session is round 0's plus round 1's turn -- its spend
    included: the model is priced at $3 in and $15 out per million tokens, so
    a reload that kept the tokens but lost the cost would fail here."""
    _unattended_config(fake_agent_bin, "0")
    with SSEFixture() as fixture:
        fixture.set_script([answer("first", usage=(40, 3)), answer("second", usage=(50, 4))])
        write_native_config(Path(os.environ["CRAZE_HOME"]) / "native", fixture.base_url, cost=(3, 15))
        work = tmp_path / "proj"
        work.mkdir()
        r0 = tmp_path / "r0"
        _big(r0 / "prompt.md", "round zero", 53_000)
        proc = _detached(craze_bin, r0, "new", "--wait", "--json", "--provider", "native", "-C", str(work), "--prompt-file", str(r0 / "prompt.md"))
        code, first = _round_done(proc, r0)
        assert code == 0 and first["status"] == "completed" and first["message"] == "first", (code, first)
        _hosts_gone()

        r1 = tmp_path / "r1"
        proc = _detached(craze_bin, r1, "send", first["short"], "--wait", "--json", "and on")
        code, second = _round_done(proc, r1)
        assert code == 0 and second["status"] == "completed" and second["message"] == "second", (code, second)
        assert second["session"] == first["session"]
        _stop_json(craze_bin, first["short"])

    t0, s0 = first["usage"]["turn"], first["usage"]["session"]
    t1, s1 = second["usage"]["turn"], second["usage"]["session"]
    assert (t0["input"], t0["output"]) == (40, 3) and (t1["input"], t1["output"]) == (50, 4), (first["usage"], second["usage"])
    # $3 and $15 per million tokens are 3e6 and 15e6 picodollars a token.
    assert t0["costPicoUsd"] == 40 * 3_000_000 + 3 * 15_000_000, first["usage"]
    assert t1["costPicoUsd"] == 50 * 3_000_000 + 4 * 15_000_000, second["usage"]
    for usage in (t0, s0, t1, s1):
        assert not usage.get("unpriced"), (first["usage"], second["usage"])
    assert s0 == t0, first["usage"]
    for key in ("input", "output", "reasoning", "cacheRead", "cacheCreation", "costPicoUsd"):
        assert s1[key] == s0[key] + t1[key], (key, first["usage"], second["usage"])
