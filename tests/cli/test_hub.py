"""The per-machine hub (plan 032 §3.5, §3.12): `craze hub` run by hand, and
the commands that start it on demand, `craze ps`, `craze new` and
`craze bridge --hub`.

The first cases start the real binary's hidden `craze hub` directly: what a
spawned hub does once it is up is the same, less its ready line. The later
ones run `craze ps` and `craze bridge --hub`, which find the hub or spawn it
(hub.Ensure re-executes craze). Every case runs under the suite's isolation
(conftest.isolate_run_env: its own HOME, CRAZE_HOME and CRAZE_RUNTIME_DIR, the
marker host_cleanup finds a hub by), and conftest's host_cleanup stops a hub a
case leaves -- which each case that starts one checks. Each step has a bound
of its own.
"""

from __future__ import annotations

import json
import os
import re
import signal
import socket
import subprocess
import threading
import time
from pathlib import Path

import pytest

import conftest
from conftest import TEST_HOST_IDLE_EXIT, seed_host_idle_exit
from test_bridge import _hello as _bridge_hello
from test_bridge import _recv_line, _send
from test_detach import _entries, _prompt
from test_tui import PTYCraze

WAIT = 10.0


def _hubs(home: Path) -> Path:
    return home / ".cache" / "craze" / "hubs"


def _host_logs(home: Path) -> Path:
    return home / ".cache" / "craze" / "host-logs"


def _home() -> Path:
    return Path(os.environ["HOME"])


def _start(craze_bin: Path, tmp_path: Path, **env: str) -> subprocess.Popen[bytes]:
    """`craze hub` in the test's environment plus env, its stderr in a file.

    A thread of its own waits for it, so it is reaped the moment it exits:
    a hub is this process's child, and a zombie still answers signal 0 --
    which, where there is no /proc to say it is one (macOS), the cleanup's
    scan would take for a hub left running.
    """
    err = (tmp_path / f"hub-stderr-{time.monotonic_ns()}.txt").open("wb")
    try:
        proc = subprocess.Popen(
            [str(craze_bin), "hub"],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=err,
            env={**os.environ, **env},
        )
    finally:
        err.close()
    threading.Thread(target=proc.wait, daemon=True).start()
    return proc


def _record_of(proc: subprocess.Popen[bytes]) -> dict:
    """The hub record naming proc, within WAIT. A hub writes its record by
    rename, so a file that does not parse is never one half-written."""
    deadline = time.monotonic() + WAIT
    while True:
        for path in sorted(_hubs(_home()).glob("*.json")):
            try:
                rec = json.loads(path.read_text(encoding="utf-8"))
            except FileNotFoundError:
                continue
            if rec.get("pid") == proc.pid:
                rec["_path"] = path
                return rec
        if proc.poll() is not None:
            pytest.fail(f"craze hub exited {proc.returncode} before its record named it")
        if time.monotonic() > deadline:
            pytest.fail(f"no hub record named pid {proc.pid} within {WAIT}s")
        time.sleep(0.02)


def _hello(sock: str) -> dict:
    """hello on the hub's socket: its result, or the test fails."""
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
        s.settimeout(WAIT)
        s.connect(sock)
        req = {"jsonrpc": "2.0", "id": 1, "method": "hello", "params": {"protocols": [1], "client": {"kind": "test"}}}
        s.sendall(json.dumps(req).encode() + b"\n")
        buf = b""
        while not buf.endswith(b"\n"):
            chunk = s.recv(65536)
            if not chunk:
                pytest.fail(f"the hub closed the connection after {buf!r}")
            buf += chunk
    resp = json.loads(buf)
    assert "error" not in resp, resp
    return resp["result"]


def _log_of(rec: dict) -> str:
    path = _host_logs(_home()) / f"hub-{rec['ns']}.log"
    try:
        return path.read_text(encoding="utf-8")
    except FileNotFoundError:
        return ""


def test_a_hub_serves_its_hello_and_stops_on_sigterm(craze_bin: Path, tmp_path: Path) -> None:
    proc = _start(craze_bin, tmp_path)
    rec = _record_of(proc)
    result = _hello(rec["socket"])
    assert result["endpoint"]["kind"] == "hub"
    assert result["endpoint"]["hostId"] == rec["hubId"]
    assert result["endpoint"]["pid"] == proc.pid
    assert result["capabilities"]["rosterSubscribe"] is True
    assert result["capabilities"]["sessionCreate"] is True, result["capabilities"]
    # The production hub answers sessions.createOptions (plan 036 §3.4), and
    # says so: a capability omitted when false, so present means true.
    assert result["capabilities"]["createOptions"] is True, result["capabilities"]
    # And sessions.saved and session.reopen both (plan 046 B1): reopen.
    assert result["capabilities"]["reopen"] is True, result["capabilities"]
    # Its hosts apply a session's recorded web search choice on a load (plan
    # 051 F.3): reopenWebSearch, beside reopen.
    assert result["capabilities"]["reopenWebSearch"] is True, result["capabilities"]
    assert "clientId" not in result
    proc.send_signal(signal.SIGTERM)
    assert proc.wait(timeout=WAIT) == 0
    assert not rec["_path"].exists(), "the hub left its record"
    assert not Path(rec["socket"]).exists(), "the hub left its socket"
    log = _log_of(rec)
    assert "stopping: SIGTERM" in log, log


def test_a_hub_nobody_uses_exits_after_its_grace(craze_bin: Path, tmp_path: Path) -> None:
    proc = _start(craze_bin, tmp_path, CRAZE_HUB_IDLE="1s")
    rec = _record_of(proc)
    assert proc.wait(timeout=WAIT) == 0
    assert not rec["_path"].exists(), "the idle hub left its record"
    assert not Path(rec["socket"]).exists(), "the idle hub left its socket"
    assert "stopping: idle" in _log_of(rec)


def test_a_killed_hub_is_replaced_by_the_next(craze_bin: Path, tmp_path: Path) -> None:
    """A SIGKILLed hub leaves its record and its socket behind; the next hub
    takes the free lock, removes the refusing socket, binds its own and writes
    its record over the stale one."""
    first = _start(craze_bin, tmp_path)
    old = _record_of(first)
    first.send_signal(signal.SIGKILL)
    first.wait(timeout=WAIT)
    assert old["_path"].exists() and Path(old["socket"]).exists(), "a SIGKILLed hub tidied up"
    second = _start(craze_bin, tmp_path)
    new = _record_of(second)
    assert new["hubId"] != old["hubId"]
    assert new["socket"] == old["socket"]
    assert _hello(new["socket"])["endpoint"]["hostId"] == new["hubId"]
    assert "removed a stale socket" in _log_of(new)
    second.send_signal(signal.SIGTERM)
    assert second.wait(timeout=WAIT) == 0


def test_the_cleanup_stops_a_hub_left_running(craze_bin: Path, tmp_path: Path, fake_agent_bin: Path) -> None:
    """A hub a test leaves -- a failed assertion, say -- is found by the
    test's marker and stopped by host_cleanup's own stop (its SIGTERM is the
    hub's teardown), with nothing reported left."""
    proc = _start(craze_bin, tmp_path)
    rec = _record_of(proc)
    assert proc.pid in conftest.marker_pids()
    assert conftest._stop_hosts(tmp_path, str(fake_agent_bin)) is None
    assert proc.wait(timeout=WAIT) == 0
    assert not rec["_path"].exists()
    assert not conftest._stray_processes(str(fake_agent_bin))


# ------------------------------------------------------------- craze ps


def _ps(craze_bin: Path, home: Path | None, *args: str) -> subprocess.CompletedProcess[bytes]:
    """`craze ps` with no terminal, in the test's environment -- its HOME
    home's when given, CRAZE_HOME then following it as the hosts' does -- so
    the hub it spawns carries the test's marker."""
    env = os.environ.copy()
    if home is not None:
        env["HOME"] = str(home)
        env.pop("CRAZE_HOME", None)
    return subprocess.run(
        [str(craze_bin), "ps", *args],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        env=env,
        timeout=3 * WAIT,
    )


def _ps_rows(out: bytes) -> list[dict[str, str]]:
    """craze ps's table, a dict a row by its header's columns."""
    lines = out.decode().rstrip("\n").split("\n")
    header = lines[0]
    assert header.split() == ["SESSION", "STATE", "PROVIDER", "MODEL", "DIR", "SINCE", "TITLE"], header
    names = header.split()
    starts = [header.index(n) for n in names]
    rows = []
    for line in lines[1:]:
        cells = [line[s : (starts[i + 1] if i + 1 < len(starts) else None)].strip() for i, s in enumerate(starts)]
        rows.append(dict(zip(names, cells)))
    return rows


def _the_hub(home: Path) -> dict:
    """The one hub record under home, its hub running and carrying this
    test's marker."""
    recs = [json.loads(p.read_text(encoding="utf-8")) for p in sorted(_hubs(home).glob("*.json"))]
    assert len(recs) == 1, recs
    rec = recs[0]
    assert conftest.pid_alive(rec["pid"]) and rec["pid"] in conftest.marker_pids(), rec
    return rec


def _cleanup_stops(rec: dict, tmp_path: Path, fake_agent_bin: Path) -> None:
    """host_cleanup's own stop leaves nothing: the hub (and every host) gone,
    its record and socket with it."""
    assert conftest._stop_hosts(tmp_path, str(fake_agent_bin)) is None
    deadline = time.monotonic() + WAIT
    while conftest.pid_alive(rec["pid"]) and time.monotonic() < deadline:
        time.sleep(0.05)
    assert not conftest.pid_alive(rec["pid"]), f"the hub outlived the cleanup: {conftest.describe_pid(rec['pid'])}"
    assert not Path(rec["socket"]).exists(), "the hub left its socket"
    assert not conftest._stray_processes(str(fake_agent_bin))


def _ready_entries(home: Path, n: int) -> list[dict]:
    """The registry's n ready entries under home, once there are."""
    deadline = time.monotonic() + WAIT
    seen: list[dict] = []
    while time.monotonic() < deadline:
        seen = [e for e in _entries(home) if e.get("ready") and e.get("crazeSessionId")]
        if len(seen) == n:
            return seen
        time.sleep(0.05)
    raise AssertionError(f"not {n} ready hosts in the registry: {seen}")


def test_ps_lists_detached_sessions_and_attach_reaches_one(
    craze_bin: Path, fake_agent_bin: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """A7: two sessions, each in a terminal of its own, every terminal hung
    up -- the hosts stay -- and `craze ps` lists both from the hub it starts:
    each one's short id, idle, its provider, its model (the fake agent's
    current one, `default`: plan 035 C11), its directory, its first prompt as
    its title. `--json` prints the hub's roster (its epoch the hub's id), each
    row's model exact; `--no-hub` reads the hosts itself and says so. Then
    `craze attach` in one session's directory reaches it."""
    monkeypatch.delenv("CRAZE_DETACH", raising=False)
    seed_host_idle_exit(tmp_path)
    work = {"first session": tmp_path / "proj-a", "second session": tmp_path / "proj-b"}
    for i, (text, ws) in enumerate(work.items()):
        ws.mkdir()
        # Each agent session an id of its own: the index keys a row by it.
        env = {"HOME": str(tmp_path), "CRAZE_FAKE_SESSION_ID": f"fake-session-{i + 1}"}
        with PTYCraze(craze_bin, fake_agent_bin, ws, setctty=True, env_extra=env) as tui:
            tui.wait_contains("grok", timeout=WAIT)
            _prompt(tui, text)
            tui.hangup(timeout=5)
    entries = {e["crazeSessionId"]: e for e in _ready_entries(tmp_path, 2)}
    assert all(conftest.pid_alive(e["pid"]) for e in entries.values()), "a host died with its terminal"

    out = _ps(craze_bin, tmp_path)
    assert out.returncode == 0 and out.stderr == b"", (out.returncode, out.stderr)
    rows = {r["SESSION"]: r for r in _ps_rows(out.stdout)}
    assert sorted(rows) == sorted(i[-8:] for i in entries), out.stdout
    for sid, e in entries.items():
        row = rows[sid[-8:]]
        ws = Path(e["workspace"])
        text = next(t for t, w in work.items() if w.resolve() == ws.resolve())
        assert row["STATE"] == "idle" and row["PROVIDER"] == "grok" and row["MODEL"] == "muse-spark-1.3", row
        assert row["DIR"] in ("~/" + ws.name, str(ws)), row
        assert row["TITLE"] == text, row
    rec = _the_hub(tmp_path)

    out = _ps(craze_bin, tmp_path, "--json")
    assert out.returncode == 0 and out.stderr == b"", out.stderr
    doc = json.loads(out.stdout)
    assert doc["epoch"] == rec["hubId"], (doc, rec)
    assert sorted(r["sessionId"] for r in doc["sessions"]) == sorted(entries), doc
    for r in doc["sessions"]:
        assert r["hostId"] == entries[r["sessionId"]]["hostId"] and r["status"] == "reachable", r
        assert r["row"]["sessionId"] == r["sessionId"] and r["row"]["activity"] == "idle", r
        assert r["row"]["model"] == "muse-spark-1.3", r

    out = _ps(craze_bin, tmp_path, "--no-hub")
    assert out.returncode == 0, out.stderr
    assert out.stderr == b"craze ps: --no-hub: reading each session's host directly\n", out.stderr
    assert sorted(r["SESSION"] for r in _ps_rows(out.stdout)) == sorted(rows)

    (sid_a,) = [s for s, e in entries.items() if Path(e["workspace"]).resolve() == work["first session"].resolve()]
    attach = PTYCraze(
        craze_bin, None, work["first session"], command=["attach"], setctty=True, env_extra={"HOME": str(tmp_path)}
    )
    with attach as view:
        view.wait_contains("echo: first session", timeout=WAIT)
        view.hangup(timeout=5)
    assert conftest.pid_alive(entries[sid_a]["pid"]), "the attach's hang-up ended the session"
    _cleanup_stops(rec, tmp_path, fake_agent_bin)


def test_ps_with_nothing_running(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """With no session, `craze ps` prints `no sessions running`, exit 0, and
    `--json` the hub's empty roster; the hub it started is the test's, and
    the cleanup stops it."""
    out = _ps(craze_bin, None)
    assert (out.returncode, out.stdout, out.stderr) == (0, b"no sessions running\n", b"")
    rec = _the_hub(_home())
    out = _ps(craze_bin, None, "--json")
    assert out.returncode == 0 and out.stderr == b"", out.stderr
    assert json.loads(out.stdout) == {"epoch": rec["hubId"], "cursor": 0, "sessions": []}, out.stdout
    _cleanup_stops(rec, tmp_path, fake_agent_bin)


def _saved_rows(out: bytes) -> list[dict[str, str]]:
    """craze ps --saved's table, a dict a row by its header's columns."""
    lines = out.decode().rstrip("\n").split("\n")
    header = lines[0]
    assert header.split() == ["SESSION", "PROVIDER", "DIR", "AGE", "TITLE"], header
    names = header.split()
    starts = [header.index(n) for n in names]
    rows = []
    for line in lines[1:]:
        cells = [line[s : (starts[i + 1] if i + 1 < len(starts) else None)].strip() for i, s in enumerate(starts)]
        rows.append(dict(zip(names, cells)))
    return rows


def test_ps_saved_lists_the_index_with_or_without_a_hub(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """Plan 046 B6: `craze ps --saved` lists the session index's saved
    sessions -- newest first, a legacy row by its provider session id's end,
    a sub-agent's left out, `-C` one directory's -- reading the index itself
    when no hub runs (and starting none) or with `--no-hub`, each said on
    stderr, and through a running hub's sessions.saved otherwise, nothing on
    stderr; `--json` is the same result byte for byte either way."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    work_a, work_b = tmp_path / "proj-a", tmp_path / "proj-b"
    work_a.mkdir()
    work_b.mkdir()
    rows = [
        {"sessionId": "p-a", "provider": "grok", "cwd": str(work_a), "title": "fix the flaky test", "pinned": False,
         "createdAt": "2026-10-12T09:00:00Z", "updatedAt": "2026-10-12T12:00:00Z",
         "crazeId": "0192f0aa-2222-7000-8000-0000000aaaa2"},
        {"sessionId": "grok-session-legacy01", "provider": "grok", "cwd": str(work_b), "title": "", "pinned": False,
         "createdAt": "2026-10-12T09:00:00Z", "updatedAt": "2026-10-12T11:00:00Z"},
        {"sessionId": "p-sub", "provider": "grok", "cwd": str(work_a), "title": "a sub-agent's", "pinned": False,
         "createdAt": "2026-10-12T09:00:00Z", "updatedAt": "2026-10-12T13:00:00Z",
         "crazeId": "0192f0aa-3333-7000-8000-000000000sub",
         "unattended": {"mode": "", "permissionMode": "bypass", "model": "", "effort": ""}},
        # A retired provider's row (plan 060 A4): kept in the index, never listed.
        {"sessionId": "p-retired", "provider": "cursor", "cwd": str(work_a), "title": "a cursor session", "pinned": False,
         "createdAt": "2026-10-12T09:00:00Z", "updatedAt": "2026-10-12T14:00:00Z",
         "crazeId": "0192f0aa-4444-7000-8000-0000000cccc4"},
    ]
    (craze_home / "sessions.jsonl").write_text("".join(json.dumps(r) + "\n" for r in rows), encoding="utf-8")
    want = [("000aaaa2", "grok", "fix the flaky test"), ("legacy01", "grok", "-")]

    def table(out: subprocess.CompletedProcess[bytes]) -> list[tuple[str, str, str]]:
        assert out.returncode == 0, out.stderr
        return [(r["SESSION"], r["PROVIDER"], r["TITLE"]) for r in _saved_rows(out.stdout)]

    out = _ps(craze_bin, None, "--saved")
    assert out.stderr == b"craze ps: no hub is running; reading the session index directly\n", out.stderr
    assert table(out) == want, out.stdout
    assert not list(_hubs(_home()).glob("*.json")), "craze ps --saved started a hub"
    out = _ps(craze_bin, None, "--saved", "--no-hub", "-C", str(work_b))
    assert out.stderr == b"craze ps: --no-hub: reading the session index directly\n", out.stderr
    assert table(out) == want[1:], out.stdout
    direct = _ps(craze_bin, None, "--saved", "--json", "--no-hub")
    assert direct.returncode == 0, direct.stderr
    doc = json.loads(direct.stdout)
    assert doc["more"] is False and [s["id"] for s in doc["sessions"]] == [rows[0]["crazeId"], "grok:grok-session-legacy01"], doc

    out = _ps(craze_bin, None)  # plain craze ps starts the hub
    assert out.returncode == 0 and out.stdout == b"no sessions running\n", (out.stdout, out.stderr)
    rec = _the_hub(_home())
    out = _ps(craze_bin, None, "--saved")
    assert out.stderr == b"", out.stderr
    assert table(out) == want, out.stdout
    via_hub = _ps(craze_bin, None, "--saved", "--json")
    assert via_hub.returncode == 0 and via_hub.stderr == b"", via_hub.stderr
    assert via_hub.stdout == direct.stdout, (via_hub.stdout, direct.stdout)
    _cleanup_stops(rec, tmp_path, fake_agent_bin)


def test_bridge_hub_answers_a_hub_hello(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """`craze bridge --hub` starts the hub and pumps: a hello on stdin is
    answered by the hub itself; stdin's end ends the bridge, exit 0. With
    `--session` too it is one stderr line, exit 1."""
    proc = subprocess.Popen(
        [str(craze_bin), "bridge", "--hub"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=os.environ.copy(),
    )
    try:
        _send(proc, _bridge_hello("1"))
        reply = json.loads(_recv_line(proc, timeout=3 * WAIT))
    finally:
        assert proc.stdin is not None
        proc.stdin.close()
    assert proc.wait(timeout=WAIT) == 0
    assert proc.stderr is not None and proc.stderr.read() == b""
    rec = _the_hub(_home())
    assert reply["id"] == "1" and reply["result"]["endpoint"] == {
        "kind": "hub",
        "hostId": rec["hubId"],
        "crazeVersion": rec["crazeVersion"],
        "pid": rec["pid"],
    }, reply

    both = subprocess.run(
        [str(craze_bin), "bridge", "--hub", "--session", "x"],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        timeout=WAIT,
    )
    assert both.returncode == 1 and both.stdout == b"", both
    assert both.stderr.startswith(b"craze bridge: --hub and --session cannot be used together") and both.stderr.count(b"\n") == 1
    _cleanup_stops(rec, tmp_path, fake_agent_bin)


# ------------------------------------------------------------- craze new


def _new(craze_bin: Path, *args: str) -> subprocess.CompletedProcess[bytes]:
    """`craze new` with no terminal, in the test's environment, so the hub it
    spawns -- and every host that hub spawns -- carries the test's marker."""
    return subprocess.run(
        [str(craze_bin), "new", *args],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        env=os.environ.copy(),
        timeout=6 * WAIT,
    )


def _started(out: subprocess.CompletedProcess[bytes], work: Path) -> str:
    """craze new's one line, `started <id> in <dir>`: the short id."""
    assert out.returncode == 0 and out.stderr == b"", (out.returncode, out.stdout, out.stderr)
    m = re.fullmatch(rb"started ([0-9a-f]{8}) in (.+)\n", out.stdout)
    assert m is not None and m.group(2).decode() == str(work), out.stdout
    return m.group(1).decode()


def _created_entry(short: str) -> dict:
    """The registry entry of the session craze new started, by its short id."""
    (entry,) = [e for e in _entries(_home()) if e.get("crazeSessionId", "").endswith(short)]
    return entry


def _ready_entry(short: str) -> dict:
    """_created_entry once it says ready, within 10 s: the host writes its
    entry's ready flag on its own, after the start craze new's answer waited
    for (X48), so the flag can follow the answer (plan 032 X69: seen on macOS
    CI)."""
    deadline = time.monotonic() + 10.0
    while True:
        entry = _created_entry(short)
        if entry.get("ready") is True:
            return entry
        assert time.monotonic() < deadline, f"the created session's entry never said ready: {entry}"
        time.sleep(0.05)


def test_new_starts_sessions_that_ps_lists(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A12: `craze new` starts a session in another directory through the hub
    it spawns -- with a first prompt and without -- and returns only once the
    session has started (its registry entry, carrying the create's request id,
    says ready on its own soon after), printing its short id and directory; the hub's hosts find the
    fake agent through `[agents]` (no agent binary crosses to them), and the
    provider is persisted as the next default. `craze ps` then lists both,
    the first titled by its prompt."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    (craze_home / "config.toml").write_text(
        f'host_idle_exit = "{TEST_HOST_IDLE_EXIT}"\n\n[agents]\ngrok = "{fake_agent_bin}"\n', encoding="utf-8"
    )
    work = tmp_path / "proj-new"
    work.mkdir()

    first = _started(_new(craze_bin, "-C", str(work), "--provider", "grok", "first", "words"), work)
    entry = _ready_entry(first)
    assert entry["workspace"] == str(work), entry
    assert entry["requestId"].startswith("new-") and entry["requestHash"].startswith("sha256:"), entry
    # The host saves its provider just after its start publishes readiness,
    # which is what craze new's answer waits for: the save can follow it
    # (SF-117), so it is awaited, within 10 s.
    deadline = time.monotonic() + 10.0
    while not re.search(r'(?m)^provider = "grok"$', (craze_home / "config.toml").read_text(encoding="utf-8")):
        assert time.monotonic() < deadline, "the created session did not persist its provider within 10s"
        time.sleep(0.05)

    second = _started(_new(craze_bin, "-C", str(work), "--provider", "grok"), work)
    assert second != first
    _ready_entry(second)
    rec = _the_hub(_home())

    deadline = time.monotonic() + WAIT
    while True:
        out = _ps(craze_bin, None)
        assert out.returncode == 0 and out.stderr == b"", out.stderr
        rows = {r["SESSION"]: r for r in _ps_rows(out.stdout)}
        if rows.get(first, {}).get("TITLE") == "first words" or time.monotonic() > deadline:
            break
        time.sleep(0.1)
    assert sorted(rows) == sorted([first, second]), out.stdout
    assert rows[first]["TITLE"] == "first words" and rows[first]["PROVIDER"] == "grok", rows[first]
    assert rows[second]["STATE"] == "idle" and rows[second]["DIR"] == str(work), rows[second]
    _cleanup_stops(rec, tmp_path, fake_agent_bin)


def test_new_with_no_default_says_how_to_choose_one(craze_bin: Path, tmp_path: Path) -> None:
    """No provider named and none configured: plain craze new says so in its
    own words, before it asks any hub (plan 037 LC-4) -- one stderr line, exit
    1, nothing started, not even a hub. --json passes the hub's own refusal
    through whole (test_new_json_refusal_is_the_wire_error)."""
    out = _new(craze_bin, "-C", str(tmp_path), "hello")
    assert out.returncode == 1 and out.stdout == b"", out
    assert out.stderr == b"craze new: no default provider yet; pass --provider grok, claude, antigravity, codex or native\n", out.stderr
    assert not list(_hubs(_home()).glob("*.json"))
    assert not [e for e in _entries(_home()) if e.get("requestId")]


def test_new_unknown_provider_is_a_usage_error(craze_bin: Path, tmp_path: Path) -> None:
    """An explicit --provider that names no provider is the usage error every
    command gives (plan 037 LC-4): exit 2, one line, before any hub is asked --
    and with --json one object in the same words too, of kind config."""
    line = 'craze: unknown provider "nosuch" (want grok, claude, antigravity, codex, or native)'
    out = _new(craze_bin, "--provider", "nosuch", "-C", str(tmp_path), "hello")
    assert (out.returncode, out.stdout, out.stderr.decode()) == (2, b"", line + "\n"), out
    out = _new(craze_bin, "--json", "--provider", "nosuch", "-C", str(tmp_path), "hello")
    assert out.returncode == 2 and out.stderr.decode() == line + "\n", out
    assert out.stdout.count(b"\n") == 1 and json.loads(out.stdout) == {
        "error": {"message": line, "kind": "config", "retryable": False}}, out
    assert not list(_hubs(_home()).glob("*.json"))


def _start_failure(out: subprocess.CompletedProcess[bytes], kind: str = "start_failed") -> str:
    """A `craze new --json` whose session did not start: the wire's error,
    whole, on stdout -- not_accepting, start_failed -- its message the cause
    after "the session did not start: ", and the same words on stderr, exit 1;
    kind what the start said of itself, on the wire and beside the error.
    Returns data.cause."""
    assert out.returncode == 1, (out.returncode, out.stdout, out.stderr)
    body = json.loads(out.stdout)
    err = body["error"]
    assert err["data"]["code"] == "not_accepting" and err["data"]["reason"] == "start_failed", err
    cause = err["data"]["cause"]
    assert err["message"] == "the session did not start: " + cause, err
    assert body["kind"] == kind and err["data"]["kind"] == kind, body
    assert out.stderr.decode() == "craze new: the session did not start: " + cause + "\n", out.stderr
    return cause


def test_new_native_with_no_key_names_the_chatgpt_plan(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """P-1 (plan 037): a native session started through the hub with no key
    anywhere fails its start with SF-143's words in data.cause -- craze auth
    login for an API key, or "craze auth login chatgpt" for a ChatGPT plan --
    over the socket and into `craze new --json`'s error. The code and the reason
    are as ever; its kind is auth, since another attempt would meet the same
    refusal, which start_failed would say a retry may get past."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    (craze_home / "config.toml").write_text(f'host_idle_exit = "{TEST_HOST_IDLE_EXIT}"\n', encoding="utf-8")
    work = tmp_path / "proj-native"
    work.mkdir()
    cause = _start_failure(_new(craze_bin, "--json", "--provider", "native", "-C", str(work)), kind="auth")
    assert cause.startswith(
        'native: no model provider has an API key \u2014 run "craze auth login" '
        '(an API key, or "craze auth login chatgpt" for a ChatGPT plan), '
    ), cause
    assert cause.endswith(f"add api_key to {craze_home / 'native' / 'providers.toml'}"), cause
    _cleanup_stops(_the_hub(_home()), tmp_path, fake_agent_bin)


def test_new_start_failure_names_the_missing_agent(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """P-1 (plan 037): a host whose agent binary is nowhere fails its start
    with LC-3's words in data.cause over the socket -- what was looked for and
    the fix, after the "agent binary not found: " prefix configuration.md
    quotes -- never exec's error. PATH holds nothing, so grok is not found
    whatever this machine has installed."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    config = craze_home / "config.toml"
    config.write_text(f'host_idle_exit = "{TEST_HOST_IDLE_EXIT}"\n', encoding="utf-8")
    work = tmp_path / "proj-missing"
    work.mkdir()
    empty = tmp_path / "empty-path"
    empty.mkdir()
    out = subprocess.run(
        [str(craze_bin), "new", "--json", "--provider", "grok", "-C", str(work)],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        env={**os.environ, "PATH": str(empty), "CRAZE_AGENT_BIN": ""},
        timeout=6 * WAIT,
    )
    cause = _start_failure(out)
    assert cause == (
        "agent binary not found: grok is not on PATH; "
        f"install it, or set [agents].grok in {config}"
    ), cause
    _cleanup_stops(_the_hub(_home()), tmp_path, fake_agent_bin)


def _same_provider(p: str) -> str:
    """The self-delegation guard's refusal of provider p (plan 052 § J2)."""
    return (f"craze: this agent already runs on {p}; use your own sub-agent tool for {p} work, "
            "not craze (--allow-same-provider overrides)")


def test_new_refuses_the_callers_own_provider(
    craze_bin: Path, fake_agent_bin: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Plan 052 § J2, J6: from Claude Code (CLAUDECODE=1, no craze marker)
    `craze new --provider claude` is refused before any hub is asked -- exit 2,
    the guard's line, and under --json the usage object. With
    CRAZE_SESSION_PROVIDER=grok beside it (a grok session Claude Code
    started) the marker wins and the guard lets claude by: the create goes to
    the hub, and its start fails at the adapter that is nowhere on an empty
    PATH, as test_new_start_failure_names_the_missing_agent's does -- no claude
    is spawned."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    config = craze_home / "config.toml"
    config.write_text(f'host_idle_exit = "{TEST_HOST_IDLE_EXIT}"\n', encoding="utf-8")
    work = tmp_path / "proj-guard"
    work.mkdir()
    monkeypatch.setenv("CLAUDECODE", "1")
    line = _same_provider("claude")
    out = _new(craze_bin, "--provider", "claude", "-C", str(work), "hello")
    assert (out.returncode, out.stdout, out.stderr.decode()) == (2, b"", line + "\n"), out
    out = _new(craze_bin, "--json", "--provider", "claude", "-C", str(work), "hello")
    assert out.returncode == 2 and out.stderr.decode() == line + "\n", out
    assert json.loads(out.stdout) == {"error": {"message": line, "kind": "usage", "retryable": False}}, out
    assert not list(_hubs(_home()).glob("*.json"))

    empty = tmp_path / "empty-path"
    empty.mkdir()
    out = subprocess.run(
        [str(craze_bin), "new", "--json", "--provider", "claude", "-C", str(work)],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        env={**os.environ, "CRAZE_SESSION_PROVIDER": "grok", "PATH": str(empty), "CRAZE_AGENT_BIN": ""},
        timeout=6 * WAIT,
    )
    cause = _start_failure(out)
    assert cause.startswith("agent binary not found: claude-agent-acp is not on PATH"), cause
    _cleanup_stops(_the_hub(_home()), tmp_path, fake_agent_bin)


def test_new_json_failure_with_its_stdout_gone_still_says_why(craze_bin: Path, tmp_path: Path) -> None:
    """A `craze new --json` failure whose stdout reader has already gone: the
    JSON object cannot be written, but craze new still exits 1 with its stderr
    line, not killed by SIGPIPE before it (plan 035 r18; cli.md's "--json
    failures"). The directory's failure comes before any hub is asked."""
    missing = tmp_path / "no-such-dir"
    r, w = os.pipe()
    os.close(r)  # the reader is gone before craze new writes a byte
    try:
        out = subprocess.run(
            [str(craze_bin), "new", "--json", "-C", str(missing), "hello"],
            stdin=subprocess.DEVNULL,
            stdout=w,
            stderr=subprocess.PIPE,
            env=os.environ.copy(),
            timeout=6 * WAIT,
        )
    finally:
        os.close(w)
    assert out.returncode == 1, (out.returncode, out.stderr)
    assert out.stderr.startswith(b"craze new: ") and str(missing).encode() in out.stderr, out.stderr


def test_new_started_with_its_stdout_gone_fails_not_silently(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """A `craze new` whose session starts but whose `started` line cannot be
    written (stdout's reader already gone) exits 1 with the write's error on
    stderr -- not 0 with nothing said, nor killed by SIGPIPE (plan 035 r19).
    The session itself started: it is listed."""
    craze_home = Path(os.environ["CRAZE_HOME"])
    craze_home.mkdir(parents=True, exist_ok=True)
    (craze_home / "config.toml").write_text(
        f'host_idle_exit = "{TEST_HOST_IDLE_EXIT}"\n\n[agents]\ngrok = "{fake_agent_bin}"\n', encoding="utf-8"
    )
    work = tmp_path / "proj-gone"
    work.mkdir()
    r, w = os.pipe()
    os.close(r)  # the reader is gone before craze new writes a byte
    try:
        out = subprocess.run(
            [str(craze_bin), "new", "-C", str(work), "--provider", "grok"],
            stdin=subprocess.DEVNULL,
            stdout=w,
            stderr=subprocess.PIPE,
            env=os.environ.copy(),
            timeout=6 * WAIT,
        )
    finally:
        os.close(w)
    assert out.returncode == 1, (out.returncode, out.stderr)
    assert b"broken pipe" in out.stderr.lower(), out.stderr
    assert [e for e in _entries(_home()) if e.get("requestId") and e.get("workspace") == str(work)], "no session started"
    _cleanup_stops(_the_hub(_home()), tmp_path, fake_agent_bin)


def test_new_json_refusal_is_the_wire_error(craze_bin: Path, fake_agent_bin: Path, tmp_path: Path) -> None:
    """SF-124: `craze new --json` refused by the hub prints one JSON object on
    stdout, {"error": <the wire's error>, "kind": ...}: .error.data.code and
    .reason are where a script reads them on the wire, and kind is the kind the
    waiting commands' errors say. The stderr line and exit 1 are as without
    --json. Nothing is started."""
    out = _new(craze_bin, "--json", "-C", str(tmp_path), "hello")
    assert out.returncode == 1, out
    assert out.stderr.startswith(b"craze new: params.provider is required") and out.stderr.count(b"\n") == 1, out.stderr
    assert out.stdout.count(b"\n") == 1, out.stdout
    body = json.loads(out.stdout)
    assert sorted(body) == ["error", "kind"] and body["kind"] == "config", body
    assert body["error"]["data"]["code"] == "bad_request" and body["error"]["data"]["reason"], body
    assert body["error"]["message"].startswith("params.provider is required"), body
    assert not [e for e in _entries(_home()) if e.get("requestId")]
    _cleanup_stops(_the_hub(_home()), tmp_path, fake_agent_bin)
