package acp

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/charliek/craze/internal/agentproc"
)

// Fixes from the sol re-reviews of C5b (items 3, 4, 8) and C4d (findings 1,
// 2): the kill's process identities and its reach when the agent exits first,
// the sever after a rate limit's handling, ReplayDone's dispatch wait, and the
// drain across an EOF.

// alive reports whether pid is a live process (not gone, not a zombie).
func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func waitPidGone(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s (pid %d) is still alive", what, pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// escapeScript starts a child in the shell's group and one in a session of
// its own, which says its pid itself once its setsid has succeeded (it is
// out of the group by then), says the group child's pid and ready, and exits
// when it is sent SIGUSR1: the trap is set first, so a signal at any point
// from ready on is an exit (during the wait, at once; before it, once the
// current command is done).
const escapeScript = `trap 'exit 0' USR1
sleep 600 & echo "g $!" >&2
perl -e 'use POSIX qw(setsid); setsid() or die "setsid: $!"; print STDERR "e $$\n"; exec "sleep", "600"' &
echo ready >&2; while :; do wait; done`

func pidsFrom(t *testing.T, out string) (group, escaped int) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 {
			n, _ := strconv.Atoi(f[1])
			switch f[0] {
			case "g":
				group = n
			case "e":
				escaped = n
			}
		}
	}
	if group == 0 || escaped == 0 {
		t.Fatalf("pids from %q", out)
	}
	t.Cleanup(func() { _ = syscall.Kill(group, syscall.SIGKILL); _ = syscall.Kill(escaped, syscall.SIGKILL) })
	return group, escaped
}

// TestStopWithinKillsWhatAnAgentThatExitedFirstLeft (review C5b item 4): the
// agent exits during the stop's grace, leaving a child in its group and one
// in a session of its own; both die — on the normal reaper and on the polling
// fallback, which does not clean the group at an exit of the agent's own.
//
// The agent exits on the test's word, right after StopWithin has read its
// tree (testAfterSnapshot), and StopWithin goes on only once that exit has
// been observed: the child in a session of its own is re-parented by then,
// so only the snapshot can still name it. A timed exit raced the read
// instead (ps -A is slow on a loaded macOS runner), and lost.
func TestStopWithinKillsWhatAnAgentThatExitedFirstLeft(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl is not installed")
	}
	for _, fallback := range []bool{false, true} {
		t.Run("fallback="+strconv.FormatBool(fallback), func(t *testing.T) {
			if fallback {
				forcePollingReaper(t)
			}
			var stderr syncBuffer
			c := spawnShell(t, escapeScript, &stderr)
			stderr.waitFor(t, "ready")
			stderr.waitFor(t, "\ne ") // the escaped child is out of the group
			group, escaped := pidsFrom(t, stderr.String())
			var exited atomic.Bool
			hook := func() {
				if err := syscall.Kill(c.child.PID(), syscall.SIGUSR1); err != nil {
					t.Errorf("signalling the agent to exit: %v", err)
					return
				}
				select {
				case <-c.Exited():
					exited.Store(true)
				case <-time.After(10 * time.Second):
					t.Errorf("the agent did not exit within 10s of its signal")
				}
			}
			prev := testAfterSnapshot.Swap(&hook)
			t.Cleanup(func() { testAfterSnapshot.Store(prev) })
			done := make(chan struct{})
			// A grace far past the agent's exit: the stop goes on at that
			// exit, never at the grace's end.
			go func() { c.StopWithin(time.Minute); close(done) }()
			waitClosed(t, done, 20*time.Second, "the stop")
			if !exited.Load() {
				t.Fatal("the stop went on before the agent's exit was observed")
			}
			waitPidGone(t, "the child in the agent's group", group)
			waitPidGone(t, "the child in a session of its own", escaped)
		})
	}
}

// TestClaudeSeverAfterTheRateLimit (review C5b item 8): an update whose rate
// limit's handling ran the stop — sever and kill — is handed to no one.
func TestClaudeSeverAfterTheRateLimit(t *testing.T) {
	r := newClaudeRig(t)
	r.client.SetRateLimitHandler(func(rl RateLimit) error {
		r.client.conn.sever()
		return nil
	})
	r.ready(t)
	r.pushUpdate(t, rigRoot, usageWith(probe2RateLimit, false))
	time.Sleep(150 * time.Millisecond)
	if got := r.log.get(); slices.Contains(got, "usage_update") {
		t.Fatalf("an update reached the session after the sever its rate limit ran: %q", got)
	}
}

// TestClaudeReplayDoneGivesUpTheDispatchWithTheHold (review C4d finding 1):
// a read-loop handler holding the dispatch — a rate limit's, before the hold
// — does not keep ReplayDone past the hold's failure.
func TestClaudeReplayDoneGivesUpTheDispatchWithTheHold(t *testing.T) {
	r := newClaudeRig(t)
	parked := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	r.client.SetRateLimitHandler(func(RateLimit) error {
		close(parked)
		<-release
		return nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := r.client.LoadSession(context.Background(), rigRoot, t.TempDir(), SessionParams{})
		done <- err
	}()
	req := r.readWithin(t, 3*time.Second, "session/load")
	r.answerWith(t, req, `{}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.pushUpdate(t, rigRoot, usageWith(probe2RateLimit, false))
	<-parked
	replayed := make(chan error, 1)
	go func() { replayed <- r.client.ReplayDone() }()
	time.Sleep(100 * time.Millisecond)
	r.client.mu.Lock()
	gen := r.client.cf.holdGen
	r.client.mu.Unlock()
	r.client.failHold(gen, ErrReplayHold)
	select {
	case err := <-replayed:
		if !errors.Is(err, ErrReplayHold) {
			t.Fatalf("ReplayDone = %v; want the hold's failure", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReplayDone stayed behind a handler holding the dispatch after the hold failed")
	}
}

// TestClaudeDrainDeliversWhatCameBeforeEOF (review C4d finding 2): a child's
// announce, its last text and its idle ending, held behind a load's reply, are
// all delivered by the drain though the agent's output ends while it runs.
func TestClaudeDrainDeliversWhatCameBeforeEOF(t *testing.T) {
	r := newClaudeRig(t)
	done := make(chan error, 1)
	go func() {
		_, err := r.client.LoadSession(context.Background(), rigRoot, t.TempDir(), SessionParams{})
		done <- err
	}()
	req := r.readWithin(t, 3*time.Second, "session/load")
	r.answerWith(t, req, `{}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r.pushUpdate(t, rigRoot, `{"sessionUpdate":"subagent_update","sessionId":"kid","title":"t","state":{"state":"running"}}`)
	r.pushUpdate(t, "kid", chunk("the last words"))
	r.pushUpdate(t, rigRoot, `{"sessionUpdate":"subagent_update","sessionId":"kid","state":{"state":"idle","stopReason":"end_turn"}}`)
	r.roundTrip(t)
	parked := make(chan struct{})
	release := make(chan struct{})
	prev := testDrainFrame
	first := true
	testDrainFrame = func() {
		if first {
			first = false
			close(parked)
			<-release
		}
	}
	t.Cleanup(func() { testDrainFrame = prev })
	replayed := make(chan error, 1)
	go func() { replayed <- r.client.ReplayDone() }()
	<-parked
	// The agent's output ends.
	if cl, ok := r.enc.w.(io.Closer); ok {
		_ = cl.Close()
	}
	waitClosed(t, r.client.conn.ReadDone(), 3*time.Second, "the read loop's end")
	close(release)
	if err := <-replayed; err != nil {
		t.Fatal(err)
	}
	got := strings.Join(r.log.get(), ",")
	if !strings.Contains(got, "agent_message_chunk@kid") || !strings.Contains(got, "sub kid idle") {
		t.Fatalf("the drain dropped what came before the EOF: %s", got)
	}
}

// TestClaudeSeverWhileTellingAnEviction (review C5c item 9): a stop that
// severs while the session is being told of an evicted child keeps the new
// child's announce from it.
func TestClaudeSeverWhileTellingAnEviction(t *testing.T) {
	r := newClaudeRig(t)
	var newSeen atomic.Bool
	r.client.SetSubagentHandler(func(n SubagentNotification) {
		if n.Evicted {
			r.client.conn.sever()
		}
		if n.ChildSessionID == "newcomer" {
			newSeen.Store(true)
		}
	})
	r.ready(t)
	for i := range childRouteCap {
		r.pushOn(t, rigRoot, `{"sessionUpdate":"subagent_update","sessionId":"idle`+strconv.Itoa(i)+`","state":{"state":"idle","stopReason":"end_turn"}}`)
	}
	r.pushUpdate(t, rigRoot, `{"sessionUpdate":"subagent_update","sessionId":"newcomer","state":{"state":"running"}}`)
	time.Sleep(150 * time.Millisecond)
	if newSeen.Load() {
		t.Fatal("the new child's announce reached the session after the sever")
	}
}

// TestStderrCopyRetiresBehindABlockedSink (review C5c item 11): on claude, a
// sink that never returns leaves the copy from the agent's pipe retired
// within the cap.
func TestStderrCopyRetiresBehindABlockedSink(t *testing.T) {
	t.Cleanup(agentproc.SetStderrWaitBoundForTest(300 * time.Millisecond))
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	sink := writerFunc(func(p []byte) (int, error) { <-release; return len(p), nil })
	c, err := Spawn(SpawnOptions{Binary: "/bin/sh", Args: []string{"-c", `echo one >&2; echo two >&2; exit 0`}, Stderr: sink, Dialect: DialectClaude})
	if err != nil {
		t.Fatal(err)
	}
	// The agent has written and exited on its own: the copy holds its words.
	waitClosed(t, c.child.Exited(), 5*time.Second, "the agent's exit")
	_ = c.Close()
	waitClosed(t, c.child.StderrDone(), 3*time.Second, "the stderr copy's retirement")
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// TestKillTreeReachesWhatACapturedMemberStartedAfterTheExit (review C5d item
// 7): on the polling reaper, a group member the stop's first snapshot caught
// starts another process during the grace and exits, and then the agent
// exits and is reaped: the late process, left in the group, is found in the
// process table and killed too.
func TestKillTreeReachesWhatACapturedMemberStartedAfterTheExit(t *testing.T) {
	forcePollingReaper(t)
	var stderr syncBuffer
	// The member forks the late process and exits: it is nobody's
	// descendant, only the group's.
	c := spawnShell(t, `sh -c 'sleep 0.4; sleep 600 & echo "b $!" >&2; exit 0' &
echo ready >&2; sleep 0.8; exit 0`, &stderr)
	stderr.waitFor(t, "ready")
	done := make(chan struct{})
	go func() { c.StopWithin(3 * time.Second); close(done) }()
	stderr.waitFor(t, "b ")
	var late int
	for _, line := range strings.Split(stderr.String(), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "b" {
			late, _ = strconv.Atoi(f[1])
		}
	}
	if late == 0 {
		t.Fatalf("no late pid in %q", stderr.String())
	}
	t.Cleanup(func() { _ = syscall.Kill(late, syscall.SIGKILL) })
	waitClosed(t, done, 10*time.Second, "the stop")
	waitPidGone(t, "the process a captured member started after the snapshot", late)
}

// TestKillTreeReachesWhatAnEscapedMemberStartedAfterTheExit (review C5d item
// 7): a captured process in a session of its own starts another during the
// grace, and then the agent exits and is reaped: the late process, a
// descendant of a captured one, is killed too.
func TestKillTreeReachesWhatAnEscapedMemberStartedAfterTheExit(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl is not installed")
	}
	forcePollingReaper(t)
	inner := filepath.Join(t.TempDir(), "inner.sh")
	if err := os.WriteFile(inner, []byte("sleep 0.4; sleep 600 & echo \"d $!\" >&2; wait\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var stderr syncBuffer
	c := spawnShell(t, `perl -e 'use POSIX qw(setsid); setsid(); exec "sh", "`+inner+`"' &
echo ready >&2; sleep 0.8; exit 0`, &stderr)
	stderr.waitFor(t, "ready")
	done := make(chan struct{})
	go func() { c.StopWithin(3 * time.Second); close(done) }()
	stderr.waitFor(t, "d ")
	var late int
	for _, line := range strings.Split(stderr.String(), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "d" {
			late, _ = strconv.Atoi(f[1])
		}
	}
	if late == 0 {
		t.Fatalf("no late pid in %q", stderr.String())
	}
	t.Cleanup(func() { _ = syscall.Kill(late, syscall.SIGKILL) })
	waitClosed(t, done, 10*time.Second, "the stop")
	waitPidGone(t, "the process an escaped member started after the snapshot", late)
}

// TestStderrSinkQueueIsClaudesAlone (review C5d item 8): every other dialect's
// copy waits for a sink that is behind and loses nothing; claude's queue drops
// what it cannot hold, and counts it.
func TestStderrSinkQueueIsClaudesAlone(t *testing.T) {
	// 600 lines of about 33KB each, by the shell's own echo: the copy reads at
	// most 32KB at a time, so the ~20MB arrive as some 600 chunks however the
	// reads coalesce, well past the queue's 256 (asyncSinkQueue), with no
	// timing in it. It used to space short lines with an external sleep 0.001
	// per line, 600 fork-execs that took 6s on an idle Mac and passed the 10s
	// bound on a loaded macOS runner under -race.
	script := `pad=$(printf "%033000d" 0); i=0; while [ $i -lt 600 ]; do echo "line $i $pad" >&2; i=$((i+1)); done; exit 0`
	for _, d := range []DialectID{DialectGrok, DialectClaude} {
		t.Run("dialect="+string(d), func(t *testing.T) {
			release := make(chan struct{})
			var got syncBuffer
			var once atomic.Bool
			sink := writerFunc(func(p []byte) (int, error) {
				if once.CompareAndSwap(false, true) {
					<-release // behind for a while, from the first write
				}
				return got.Write(p)
			})
			c, err := Spawn(SpawnOptions{Binary: "/bin/sh", Args: []string{"-c", script}, Stderr: sink, Dialect: d})
			if err != nil {
				t.Fatal(err)
			}
			if d == DialectClaude {
				// The agent writes everything while the sink is behind.
				waitClosed(t, c.child.Exited(), 10*time.Second, "the agent's exit")
				close(release)
			} else {
				// Held back by the sink: let go once it has been for a while.
				time.Sleep(500 * time.Millisecond)
				close(release)
				waitClosed(t, c.child.Exited(), 10*time.Second, "the agent's exit")
			}
			_ = c.Close()
			lines := strings.Count(got.String(), "\n")
			switch {
			case d != DialectClaude && (lines != 600 || c.StderrDropped() != 0):
				t.Fatalf("%d lines reached the sink, %d chunks dropped; want all 600 and none", lines, c.StderrDropped())
			case d == DialectClaude && (c.StderrDropped() == 0 || lines >= 600):
				t.Fatalf("%d lines reached the sink, %d chunks dropped; want the queue's overflow dropped and counted", lines, c.StderrDropped())
			}
		})
	}
}
