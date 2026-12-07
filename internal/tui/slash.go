package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/charliek/craze/internal/agent"
	"github.com/charliek/craze/internal/backend"
	"github.com/charliek/craze/internal/engine"
)

// slashMaxRows is the menu's natural height — grok-build's window, and the
// most rows the band ever asks the layout for. The list itself is uncapped:
// the band windows onto it, so the whole catalog stays reachable.
const slashMaxRows = 8

// slashNameCap is the widest the name column ever grows, in cells. Names this
// long are pathological — grok's run to about twenty — and without
// a ceiling one of them would push every description off the row it shares the
// band with. Past the cap the name is clamped with an ellipsis, so the cost
// stays on the row that earned it.
const slashNameCap = 28

type slashItem struct {
	Name, Desc string
	Builtin    bool
	Skill      bool
	// Plugin is the plugin id a row craze owns came from, and Qualified its
	// plugin:name spelling. Plugin != "" is the whole marker: only those rows
	// answer to a second spelling in the filter and the accept, so an agent
	// command whose advertised name happens to hold a colon — grok's
	// codex:review — stays the single name it has always been.
	Plugin, Qualified string
}

// labeledDesc is the description as the row draws it, with what the entry is
// named after it. A plugin row says which plugin it came from, because the four
// /rescue commands on a real machine are told apart by nothing else; a disk
// skill keeps the (skill) it has had since 009. An entry that described itself
// with nothing still gets the label, which is more than the bare name says.
func (it slashItem) labeledDesc() string {
	label := ""
	switch {
	case it.Plugin != "":
		label = "(" + it.Plugin + ")"
	case it.Skill:
		label = "(skill)"
	default:
		return it.Desc
	}
	if strings.TrimSpace(it.Desc) == "" {
		return label
	}
	return it.Desc + " " + label
}

// qualifiedAlias is the second spelling a row answers to, or "" when it has
// none. Only a plugin row has one, and only while its displayed name is the
// bare one: a row already showing plugin:name is matched by the name buckets,
// and putting it in the qualified ones too would move it behind every other
// prefix hit. This is the one place the "answers to two names" rule is spelled
// out — the filter, the Enter rule and the accept all ask it here.
func (it slashItem) qualifiedAlias() string {
	if it.Plugin == "" || it.Qualified == "" || strings.EqualFold(it.Qualified, it.Name) {
		return ""
	}
	return it.Qualified
}

// builtinSlash is craze's fixed builtins — help, model, clear, tasks, theme,
// rename, plan, ask, agent, exit — with the descriptions the menu draws: the
// reserved rows of agent's descriptor table (agent.SlashBuiltins), the one
// place a builtin's name and sentence are written, so the menu here and the
// catalog a host sends cannot describe one differently (plan 043 D1, P12).
// Each call returns a slice of its own, as it always has.
func builtinSlash() []slashItem { return slices.Clone(reservedSlash) }

// reservedSlash is builtinSlash's rows, read off the table once.
var reservedSlash = func() []slashItem {
	var out []slashItem
	for _, b := range agent.SlashBuiltins() {
		if b.Reserved {
			out = append(out, menuBuiltin(b.Item))
		}
	}
	return out
}()

// tableBuiltin is the table's row named name as a menu row — /btw and
// /connect, the two builtins that are not reserved and are listed only where
// the session has them (btwBuiltin, connectBuiltin). A name the table lacks is
// a programming error, and the package fails at init rather than drawing a
// blank row.
func tableBuiltin(name string) slashItem {
	for _, b := range agent.SlashBuiltins() {
		if b.Item.Name == name {
			return menuBuiltin(b.Item)
		}
	}
	panic("tui: the slash table has no builtin " + name)
}

// menuBuiltin is a row of the table as the menu draws it.
func menuBuiltin(it agent.SlashItem) slashItem {
	return slashItem{Name: it.Name, Desc: it.Description, Builtin: true}
}

// sessionsBuiltin is /sessions (plan 030 §3.10): the session list, a
// builtin only where there is one (Config.Sessions) — so without it the
// catalog, the menu and /help are exactly what they always were, and
// builtinNamed, which knows the fixed set alone, never names it. It is this
// client's own row, never the host's (plan 043 P13): projectSlash adds it.
var sessionsBuiltin = slashItem{Name: "sessions", Desc: "Every session on this machine", Builtin: true}

func builtinNamed(name string) bool {
	want := strings.ToLower(name)
	for _, b := range builtinSlash() {
		if b.Name == want {
			return true
		}
	}
	return false
}

func parseSlashLine(s string) (name, args string, ok bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "/") || strings.ContainsRune(s, '\n') {
		return "", "", false
	}
	rest := strings.TrimSpace(s[1:])
	if rest == "" {
		return "", "", true
	}
	fields := strings.Fields(rest)
	name = strings.ToLower(fields[0])
	args = strings.Join(fields[1:], " ")
	return name, args, true
}

// slashCatalog is the menu's rows, which /help, the filter, the accept and
// the Enter rule all read (plan 043 §3.4 D7, P14): the session's slash
// catalog as this client shows it (projectSlash). The catalog is the one its
// host published (hostSlash) when there is one, and otherwise the one the
// host would have published, built here by the same builder from what this
// client holds (localSlash) — so the menu is one list, row for row, whichever
// way it came, and only where the skills were found differs: the host's scan,
// or this client's own.
//
// Nothing that runs a command reads it. handleEnter and runBuiltin dispatch by
// name, and refuse what they refuse, whatever the catalog lists (P14).
func (m Model) slashCatalog() []slashItem {
	rows, ok := m.hostSlash()
	if !ok {
		rows = m.localSlash()
	}
	return m.projectSlash(rows)
}

// hostSlash is the catalog the session's host published, and whether the menu
// draws from it: a session whose backend says it publishes one
// (SessionInfo.SlashCatalog, a live ACP or native session, in process or over
// the socket) and whose catalog the mirror holds — which is not yet so before
// its install delta has been folded, never so after a start that failed
// before it, and not so after a snapshot that left the catalog out or cut it
// (recompute). Everywhere else — a host from before the catalog, a session
// that is not craze's own, an unstarted session, a bare Model — the menu
// builds its own (localSlash). An empty section — one that cleared the
// catalog, or a malformed one the decoder read as no rows (plan 043 A13) — is
// held as none too (the fold keeps no empty catalog), on purpose: no live
// session sends one, since its builtins are always listed, and for a section
// that came to nothing the menu built here is the useful answer.
func (m Model) hostSlash() ([]agent.SlashItem, bool) {
	if m.eng == nil || m.snap.Slash == nil || !m.info().SlashCatalog {
		return nil, false
	}
	return m.snap.Slash, true
}

// localSlash is the catalog the session's host would publish, built here
// (P14) by the builder every host runs, over the same snapshot facts
// (agent.SlashCatalogWith) — under the capabilities this client's backend
// advertised (caps), never this binary's provider table, which over a socket
// need not be the host's — and the disk skills this client scanned itself
// (rescanSkills), which it keeps for this path alone.
func (m Model) localSlash() []agent.SlashItem {
	return agent.SlashCatalogWith(m.snap, m.caps(), m.skills).Items
}

// slashHosted reports whether the menu draws from the host's catalog
// (hostSlash): its disk skills are then the host's to find, and a bare "/"
// does not walk the disk here.
func (m Model) slashHosted() bool {
	_, ok := m.hostSlash()
	return ok
}

// projectSlash is a catalog as this client's menu lists it: the client's half
// of the catalog's contract (protocol.md "Which rows a client shows"), applied
// the same way to the host's catalog and to the one built here.
//
//   - A row this client cannot run is hidden, and only that row (P17): one
//     whose source, requires, run kind, method, picker, local action or
//     argument it does not know (slashRowRuns), a builtin its dispatch does not
//     answer to by that name (dispatchesBuiltin), and a malformed one — a name,
//     a plugin id or a qualified spelling that is not one token.
//   - requires "aside" shows where the session answers side questions
//     (btwOffered), requires "stop" where Stop ends it (stopOffered) — bar
//     the builtin /exit, which always shows: it is this client's own quit
//     (requestQuit), which detaches where the host cannot stop the session
//     (stopquit.go), so the menu lists it as it always has — and requires
//     "effort" where the current model has an effort option, or a model
//     switch of this client's is pending (effortClaimed, plan 047 D4).
//   - Of each name, case-insensitively, the first row shown is kept (plan 043
//     A1): a hidden row claims nothing, so the menu of a session without
//     aside (claude's, codex's, antigravity's) shows an agent's own /btw
//     where the builtin's is hidden.
//   - /sessions is this client's own row (P13), added before /exit where
//     there is a session list, and it wins over a catalog row of its name,
//     which it hides; without a list, an agent's own /sessions shows.
//   - An unavailable row is listed (P15): the mode rows of a session that
//     shows modes, one it did not advertise among them, which runBuiltin
//     refuses as it always has.
//
// A row's source sets the flags everything downstream reads — Builtin,
// Skill, and a plugin row's Plugin and Qualified (labeledDesc,
// qualifiedAlias) — and its description and plugin id are folded onto one
// line as the band needs them, which a catalog the builder made already is
// (DisplayLine is idempotent) and one from a host that did not is made here.
func (m Model) projectSlash(rows []agent.SlashItem) []slashItem {
	gates := slashGates{btw: m.btwOffered(), stop: m.stopOffered(), effort: m.effortClaimed()}
	list := m.sessions != nil
	out := make([]slashItem, 0, len(rows)+1)
	seen := make(map[string]struct{}, len(rows)+1)
	if list {
		seen[sessionsBuiltin.Name] = struct{}{}
	}
	placed := !list
	for _, it := range rows {
		if !m.slashRowRuns(it, gates) {
			continue
		}
		n := strings.ToLower(it.Name)
		if !placed && it.Source == agent.SlashSourceBuiltin && n == "exit" {
			out = append(out, sessionsBuiltin)
			placed = true
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, menuRow(it))
	}
	if !placed {
		// A catalog with no /exit — no host's — still gets the list's row.
		out = append(out, sessionsBuiltin)
	}
	return out
}

// menuRow is a catalog row as the menu draws it.
func menuRow(it agent.SlashItem) slashItem {
	row := slashItem{Name: it.Name, Desc: sanitizeLine(it.Description)}
	switch it.Source {
	case agent.SlashSourceBuiltin:
		row.Builtin = true
	case agent.SlashSourceSkill:
		row.Skill = true
	case agent.SlashSourcePlugin:
		row.Plugin, row.Qualified = sanitizeLine(it.Plugin), it.Qualified
	}
	return row
}

// slashGates is what a row's Requires can name, as this client reads it,
// read once per catalog by projectSlash: btwOffered, stopOffered and
// effortClaimed.
type slashGates struct {
	btw, stop, effort bool
}

// slashRowRuns reports whether this client shows catalog row it — whether it
// knows everything the row says and could run it (projectSlash's first two
// rules), under the gates its Requires names.
func (m Model) slashRowRuns(it agent.SlashItem, g slashGates) bool {
	if !slashNameOK(it.Name) {
		return false
	}
	switch it.Source {
	case agent.SlashSourceAgent, agent.SlashSourceSkill:
	case agent.SlashSourceBuiltin:
		if !m.dispatchesBuiltin(it.Name) {
			return false
		}
	case agent.SlashSourcePlugin:
		// Both spellings have to be typable, not just the displayed one: the
		// filter and the accept offer the qualified name too.
		if !slashNameOK(it.Plugin) || (it.Qualified != "" && !slashNameOK(it.Qualified)) {
			return false
		}
	default:
		return false
	}
	switch it.Requires {
	case "":
	case agent.SlashRequiresStop:
		// /exit is this client's own quit, offered whatever the host serves
		// (projectSlash); any other row that needs session.stop is not.
		if !g.stop && (it.Source != agent.SlashSourceBuiltin || !strings.EqualFold(it.Name, "exit")) {
			return false
		}
	case agent.SlashRequiresAside:
		if !g.btw {
			return false
		}
	case agent.SlashRequiresEffort:
		if !g.effort {
			return false
		}
	default:
		return false
	}
	return slashRunKnown(it.Run)
}

// stopOffered reports whether Stop ends this session (SessionInfo.Stop): in
// process always, over the socket where the host serves session.stop.
func (m Model) stopOffered() bool { return m.eng != nil && m.info().Stop }

// dispatchesBuiltin reports whether handleEnter runs a builtin named name as
// craze's own rather than sending it to the agent: the fixed set (builtinNamed),
// /btw and /effort — whose rows require aside and effort, and handleEnter's
// gates are the same facts (btwOffered, effortClaimed; plan 047 D4) — and
// /connect and /websearch on a native session. A builtin row of any other name is one a
// later host added, and Enter would send it as text, so the menu does not
// offer it.
func (m Model) dispatchesBuiltin(name string) bool {
	switch name = strings.ToLower(name); name {
	case btwBuiltin.Name, effortBuiltin.Name:
		return true
	case connectBuiltin.Name, websearchBuiltin.Name:
		return m.connectOffered()
	}
	return builtinNamed(name)
}

// slashRunKnown reports whether this client knows what running r means: its
// kind, and for that kind the method, the picker or the local action it
// names, and the argument it takes — every value a later host might add is
// one it does not (P17, plan 043 A9).
func slashRunKnown(r agent.SlashRun) bool {
	switch r.Arg {
	case agent.SlashArgNone, agent.SlashArgOptional, agent.SlashArgRequired:
	default:
		return false
	}
	switch r.Kind {
	case agent.SlashRunPrompt, agent.SlashRunAside, agent.SlashRunUnavailable:
		return true
	case agent.SlashRunMethod:
		switch r.Method {
		case agent.SlashMethodSetTitle, agent.SlashMethodSet, agent.SlashMethodStop:
			return true
		}
	case agent.SlashRunPicker:
		return r.Picker == "model" || r.Picker == "effort"
	case agent.SlashRunLocal:
		switch r.Local {
		case "help", "clear", "tasks", "theme", "connect", "websearch":
			return true
		}
	}
	return false
}

// slashNameOK keeps the catalog to names a token could hold: agent.SlashNameOK,
// which says why, and which the host's catalog builder applies too (plan 043
// C1 moved it there with the catalog).
func slashNameOK(name string) bool { return agent.SlashNameOK(name) }

// slashToken is the slash token under the cursor: [start,end) are byte offsets
// into value on rune boundaries, name is the token without its "/", and ok
// says the cursor sits inside a token that is one.
//
// The token is the maximal run of non-whitespace runes containing the cursor,
// where containing means start <= cursor <= end. The inclusive end is what
// keeps the menu up with the cursor right after the last rune typed, and the
// space that follows closes it. Because the run is maximal, a token beginning
// with "/" has that "/" at offset 0 or after whitespace by construction, which
// is what keeps `foo/bar` and `https://x` out of the menu without a second
// test. A bare "/" is a token with an empty name and opens the whole catalog —
// browsing is the point.
//
// Whitespace is unicode.IsSpace on both sides, so a newline ends a token (a
// slash on the second line of a draft completes like any other) and a
// non-breaking space before the "/" does not silence the menu. grok-build
// rejects a bare mid-text "/" and tests ASCII whitespace only; both are
// deliberate deviations.
func slashToken(value string, cursor int) (start, end int, name string, ok bool) {
	cursor = min(max(cursor, 0), len(value))
	start = cursor
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(value[:start])
		if unicode.IsSpace(r) {
			break
		}
		start -= size
	}
	end = cursor
	for end < len(value) {
		r, size := utf8.DecodeRuneInString(value[end:])
		if unicode.IsSpace(r) {
			break
		}
		end += size
	}
	if end <= start || value[start] != '/' {
		return 0, 0, "", false
	}
	return start, end, value[start+1 : end], true
}

// slashTokenKey identifies the token being completed: where it starts and what
// has been typed into it. Esc records it and relayout compares it, so the menu
// hides for exactly one token and comes back the moment the token under the
// cursor is another one — typed into, deleted from, or left behind by an arrow
// key. A real token's key is never empty, so an empty slashHideKey hides
// nothing.
func slashTokenKey(start int, name string) string {
	return strconv.Itoa(start) + ":" + name
}

// slashMenuOpen is the band's whole gate: a token under the cursor that Esc
// has not hidden, and nothing covering the composer. A card suspends the menu
// rather than closing it (§3.11) and a dialog now suppresses it too, and both
// fall out of composerCovered — so no flag of its own, and the band and the
// keys cannot disagree about when it is up.
func (m Model) slashMenuOpen() bool {
	if m.composerCovered() {
		return false
	}
	// A shell draft has no slash tokens in it, whatever it looks like: `!ls
	// /usr` is a path the shell will resolve, not a command craze would offer
	// to complete; nor has a side view's follow-up, a question and never a
	// command (composerPlain, plan 040 §3.6). Suppressing it here rather than
	// in the filter is what keeps the band and the keys agreeing — Tab, Enter
	// and Esc all read slashRows, which reads this (plan 022 §3.6).
	if m.composerPlain() {
		return false
	}
	start, _, name, ok := slashToken(m.input.Value(), m.composerCursorOffset())
	return ok && m.slashHideKey != slashTokenKey(start, name)
}

// slashRows is how many rows the menu has this frame: its natural height
// capped by the room the layout leaves the overlay.
//
// It reads OverlayCap rather than the drawn region because a key is handled
// before the frame it belongs to is laid out: the keystroke that opened the
// menu left the previous layout with a zero-row overlay. The cap — what the
// transcript can spare above its minimum — does not move when the menu opens,
// so it already says what the next frame will grant. OverlayCap is already
// floored at zero where it is recorded (layout.go), so nothing re-clamps it.
func (m Model) slashRows() int { return m.slashRowsFor(m.filteredSlash()) }

// slashRowsFor is slashRows for a caller that already holds the matches, so
// one Update does not build the catalog a second time only to count it.
func (m Model) slashRowsFor(items []slashItem) int {
	return min(m.overlayRowsFor(items), m.lay.OverlayCap)
}

// slashActive is the menu the keyboard can reach. Zero matches and a band the
// layout granted zero rows are the same thing to a key: nothing is on screen,
// so Tab, Enter, Esc, PgUp/PgDn and the arrows mean what they mean with no
// menu at all.
func (m Model) slashActive() bool { return m.slashRows() > 0 }

// handleSlashKey is the band's keyboard, called only with the band up and the
// rows it was granted. Tab accepts the highlighted row; the arrows move the
// selection with wrap; PgUp/PgDn page by the rows the user can see, clamped
// rather than wrapped, because a page that jumped to the far end of the
// catalog is not a page. Enter is not here: §3.3 pins its position inside
// handleEnter, between the confirm and the queue edit's save.
func (m Model) handleSlashKey(k string, rows int) Model {
	if k == "tab" {
		if name, ok := m.slashTypedBuiltin(); ok {
			// The builtin the token spells, not the row the menu offers in
			// its place (slashTypedBuiltin).
			return m.acceptSlashRow(slashItem{Name: name, Builtin: true})
		}
		return m.acceptSlash(m.slashSel)
	}
	items := m.filteredSlash()
	switch k {
	case "down":
		m.slashSel = (m.slashSel + 1) % len(items)
	case "up":
		m.slashSel = (m.slashSel - 1 + len(items)) % len(items)
	case "pgdown":
		m.slashSel = min(m.slashSel+rows, len(items)-1)
	case "pgup":
		m.slashSel = max(m.slashSel-rows, 0)
	}
	return m
}

// slashBuiltinsEligible is pin 5, defined by what Enter can actually run:
// parseSlashLine trims the draft and refuses a newline, so a builtin is only
// ever dispatched when the token is the draft's first non-whitespace run and
// the draft is one line. Offering /help where Enter could only send the text
// would be a lie, so the builtins are dropped before the filter runs.
func slashBuiltinsEligible(value string, start int) bool {
	return !strings.ContainsRune(value, '\n') && strings.TrimSpace(value[:start]) == ""
}

// filteredSlash is the menu's rows: the eligible catalog in four buckets —
// displayed-name prefix, qualified-only prefix, displayed-name substring,
// qualified-only substring — each in catalog order, each row in its first
// bucket only, case insensitive. A row craze does not own has no second
// spelling, so it can only land in buckets 1 and 3, which is 009's pin 3
// unchanged. The qualified buckets are what make /git-commands: a query at
// all: an agent's own rows answer to their advertised name alone, so the
// spelling exists only because craze resolves it. No fuzzy matcher and no cap — the band windows
// onto this list, so the whole catalog stays reachable by scrolling.
func (m Model) filteredSlash() []slashItem {
	value := m.input.Value()
	start, _, name, ok := slashToken(value, m.composerCursorOffset())
	if !ok {
		return nil
	}
	builtins := slashBuiltinsEligible(value, start)
	q := strings.ToLower(name)
	var prefix, qualPrefix, sub, qualSub []slashItem
	for _, it := range m.slashCatalog() {
		if it.Builtin && !builtins {
			continue
		}
		n := strings.ToLower(it.Name)
		qual := strings.ToLower(it.qualifiedAlias())
		switch {
		case strings.HasPrefix(n, q):
			prefix = append(prefix, it)
		case qual != "" && strings.HasPrefix(qual, q):
			qualPrefix = append(qualPrefix, it)
		case q != "" && strings.Contains(n, q):
			sub = append(sub, it)
		case q != "" && qual != "" && strings.Contains(qual, q):
			qualSub = append(qualSub, it)
		}
	}
	// Concat of four empty buckets is nil, which is the "no matches" the
	// callers test with len().
	return slices.Concat(prefix, qualPrefix, sub, qualSub)
}

// slashExactlyTyped is grok-build's Enter rule: a token that already spells the
// highlighted row is not completed again, it is run or sent. A bare "/" spells
// nothing, so Enter there accepts the first row instead of sending "/". A
// token that spells a builtin the host's catalog hides is run too
// (slashTypedBuiltin).
func (m Model) slashExactlyTyped() bool {
	_, _, name, ok := slashToken(m.input.Value(), m.composerCursorOffset())
	if !ok || name == "" {
		return false
	}
	if _, ok := m.slashTypedBuiltin(); ok {
		return true
	}
	items := m.filteredSlash()
	if m.slashSel < 0 || m.slashSel >= len(items) {
		return false
	}
	it := items[m.slashSel]
	// Either spelling of a plugin row is the row fully typed: both resolve to
	// the same entry on the wire, so completing one into the other would be
	// the menu rewriting a name that already works. name is non-empty here, so
	// a row with no alias cannot match the "" qualifiedAlias returns.
	return strings.EqualFold(name, it.Name) || strings.EqualFold(name, it.qualifiedAlias())
}

// slashTypedBuiltin is the builtin the token under the cursor spells in full
// where the host's catalog has none to show (astra C3 T5): a name this
// client's dispatch answers to (dispatchesBuiltin), which the menu built here
// lists as craze's own row (localSlash) and the menu shown — the host's
// catalog, projected — does not, as when a later host gives /help an action
// this client does not know (hidden, P17) and offers a /helpful. Enter runs
// it and Tab completes it, as they did when the menu was always built here
// and the builtin's row was the first match: a fully typed /help opens help
// rather than completing to /helpful. Only while the selection is still on the
// first row — a row the user moved to is the row they meant — and only where
// builtins are offered at all (slashBuiltinsEligible).
//
// With the catalog every host sends today the two menus are one list, so this
// finds nothing and Enter and Tab are exactly what they were; a builtin the
// menu built here does not list either — /plan on a session with no modes —
// is completed as it always was.
func (m Model) slashTypedBuiltin() (string, bool) {
	value := m.input.Value()
	start, _, name, ok := slashToken(value, m.composerCursorOffset())
	if !ok || name == "" || m.slashSel != 0 || !slashBuiltinsEligible(value, start) {
		return "", false
	}
	name = strings.ToLower(name)
	if !m.dispatchesBuiltin(name) || !m.slashHosted() {
		return "", false
	}
	// Case-insensitively, as the projection, the filter and dispatch all match
	// names: a host's /HELP is the builtin it names (sol, C3 fix review).
	builtin := func(it slashItem) bool { return it.Builtin && strings.EqualFold(it.Name, name) }
	if slices.ContainsFunc(m.slashCatalog(), builtin) || !slices.ContainsFunc(m.projectSlash(m.localSlash()), builtin) {
		return "", false
	}
	return name, true
}

// noAnswerRenameNote is /rename's note when SetTitle did not answer in time
// (ErrNoAnswer): the command may have run, so the note says the title may have
// changed, and the status line shows the fold's title.
const noAnswerRenameNote = "no answer from the session — the title may have changed"

// renamed is what a rename that landed shows: the new name, from the result —
// an overlay asserting the title is title until the rename's own delta is
// folded (§3.12's table; noteResult) — and the note. cause is the SetTitle's
// command; "" (no backend, so no command) installs nothing.
func (m Model) renamed(title, cause string) Model {
	m.noteResult(resultEntry{kind: resultTitle, cause: cause, title: title})
	m.addNote("renamed to " + title)
	return m
}

func (m Model) runBuiltin(name, args string) (tea.Model, tea.Cmd) {
	// Every branch consumes the draft — clearing it, replacing it, or sending
	// it — so the menu that draft opened goes with it. (An /effort level that
	// names nothing keeps its draft for the user to correct, runEffort.)
	m.resetSlash()
	switch name {
	case "help":
		m.input.SetValue("")
		return m.openHelp(), nil
	case "sessions":
		m.input.SetValue("")
		return m.openSessions()
	case "connect":
		// Reached on a native session alone (handleEnter; plan 031 §3.9).
		m.input.SetValue("")
		return m.openConnect()
	case "exit":
		m.input.SetValue("")
		return m.requestQuit()
	case "clear":
		// Nothing pending survives a clear: a queued message sent minutes
		// later, into a transcript that no longer shows why it was queued, is
		// worse than losing it. The pending state goes first, because ending
		// an edit puts the displaced draft back into the composer — so the
		// draft and the transcript go in the chain's continuation, once the
		// queue has answered (§3.12).
		return m.clearPending(func(m Model) (Model, tea.Cmd) {
			// The draft goes with its sidecar, the chip numbering starting
			// again at 1 (plan 033 §3.3, clearDraft).
			m.clearDraft()
			m.clearTranscript()
			return m, nil
		})
	case "tasks":
		m.input.SetValue("")
		return m.cycleTasks()
	case "websearch":
		return m.runWebSearch(args)
	case "theme":
		m.input.SetValue("")
		if args == "" {
			return m.openThemePicker(), nil
		}
		return m.setThemeNamed(args), nil
	case "rename":
		// The draft is consumed whichever way this goes: the command has been
		// read, and leaving it in the composer would invite a second run of it.
		m.input.SetValue("")
		// The one title normalization craze has (plan 043 P9): what a
		// session.create's title, craze serve --title and craze new --title
		// go through too — the session's own ingestion scrub, then this
		// package's own sanitizeLine and cap, the ends trimmed
		// (engine.NormalizeTitle) — so a name given here and the same name
		// given at create are the same title, and the one the session and
		// its index row end up holding.
		title := engine.NormalizeTitle(args)
		if title == "" {
			m.addError("usage: /rename <title>")
			return m, nil
		}
		if !m.sessionReady() {
			// There is no snapshot to rename yet, and no session id to write
			// the index row against.
			m.addError("session is still starting")
			return m, nil
		}
		if m.eng == nil {
			return m.renamed(title, ""), nil
		}
		// SetTitle renames, pins and records the row (plan 021 §3.8), and can
		// wait on the index's lock, so it goes through the command gate
		// (§3.12): the call runs off the Update, and everything that followed
		// it — here, and nothing in handleEnter, handleKey or update after this
		// returns — is its continuation. The command id is minted now, in the
		// Update that issued it.
		c := m.nextCmd()
		return m.run(gateDeadline,
			func(ctx context.Context, b backend.Backend) (any, error) {
				return nil, b.SetTitle(ctx, c, title)
			},
			func(m Model, r gateReply) (Model, tea.Cmd) {
				// Three different failures come back from it:
				//
				//   - no answer in time (ErrNoAnswer): the rename may or may not
				//     have happened, so the title is the fold's and the note says
				//     the outcome is unknown;
				//   - the rename itself was refused — the log's outbox is backed
				//     up — and nothing was renamed or pinned, so the note and
				//     the row would both be saying something untrue: the error
				//     alone;
				//   - the rename happened and only the index write failed
				//     (ErrIndexWrite), which is the error row writeIndex used to
				//     draw, followed by the note, in that order, because the
				//     session really is renamed.
				switch err := r.err; {
				case err == nil:
				case errors.Is(err, ErrNoAnswer):
					m.recompute()
					m.addNote(noAnswerRenameNote)
					return m, nil
				case !errors.Is(err, engine.ErrIndexWrite):
					m.addError(err.Error())
					return m, nil
				default:
					m.addError(indexWriteText(err))
				}
				return m.renamed(title, c.Cause()), nil
			})
	case "model":
		if args == "" {
			m.input.SetValue("")
			return m.showModelDialog()
		}
		id, effortArg, err := resolveModelArgs(m.snap, args, m.effortShorthand())
		if err != nil {
			m.input.SetValue("")
			m.addError(err.Error())
			return m, nil
		}
		return m.applyModelEffort(id, effortArg)
	case "effort":
		// Reached where the session has an effort option alone (handleEnter;
		// plan 047 D4).
		return m.runEffort(args)
	case "plan", "ask", "agent":
		m.input.SetValue("")
		if !m.showModes() {
			m.addError("mode " + name + " is not advertised")
			return m, nil
		}
		id, ok := agent.ResolveMode(name, modeIDs(m.snap.Modes))
		if !ok {
			m.addError("mode " + name + " is not advertised")
			return m, nil
		}
		return m.applyMode(id)
	}
	return m.send()
}

func modeIDs(modes []agent.ModeInfo) []string {
	ids := make([]string, 0, len(modes))
	for _, m := range modes {
		ids = append(ids, m.ID)
	}
	return ids
}

func (m Model) applyMode(id string) (tea.Model, tea.Cmd) {
	if id == "" || id == m.snap.CurrentMode || m.eng == nil {
		return m, nil
	}
	prev := m.snap.CurrentMode
	// The generation is what the answer is matched on, not the mode id: see
	// Model.modeGen. It is captured for the closure here, because m.modeGen
	// belongs to a copy the next change is free to bump.
	m.modeGen++
	m.modeInFlight = id
	gen := m.modeGen
	// The answer carries the session generation, and the call the backend
	// epoch, both read here, in the Update (issued, dispatchCtx). The revision
	// the mode section stood at when this asked is the request's record
	// (revertModeMsg).
	eng, cmd, at, iss, base := m.eng, m.nextCmd(), m.modeRev, m.issue(), dispatchCtx(m.eng)
	// Optimistic: the chip flips now, by the request's overlay, and holds
	// until the request is refused, a newer one replaces it, or its own delta
	// is folded (plan 027 §3.13).
	m.requestMode(gen, cmd.Cause(), id)
	// Leaving the mode the plan was made in retires the offer with it, and the
	// kill is recorded against the turn so a late ending cannot bring it back.
	m.retirePlanOffer()
	m.addNote(modeNote(m.snap.Modes, id))
	return m, func() tea.Msg {
		// Bounded, so an agent that never answers produces a revert instead of
		// pinning the chip for ever. See modeCallTimeout.
		ctx, cancel := context.WithTimeout(base, modeCallTimeout)
		defer cancel()
		res, err := eng.Set(ctx, cmd, engine.Setting{Kind: engine.SettingMode, Value: id})
		if err != nil {
			return revertModeMsg{issued: iss, gen: gen, prev: prev, err: err, at: at}
		}
		// Every success reaches the reducer with what it confirmed (§3.13):
		// the session's word, not the request.
		return modeAppliedMsg{issued: iss, gen: gen, id: res.Value, rev: res.Rev}
	}
}

// modeNote is what a mode change writes to the transcript: the id, and the
// agent's own description of the mode when it advertised one. Notes render
// dim as a whole, so the description needs no style of its own.
func modeNote(modes []agent.ModeInfo, id string) string {
	note := "mode → " + id
	for _, md := range modes {
		if md.ID == id && md.Description != "" {
			return note + " · " + sanitizeLine(md.Description)
		}
	}
	return note
}

// resolveModelArgs reads `/model`'s argument into a model id and an effort
// candidate. With the shorthand on (effortShorthand) the model is resolved
// first and the last word may be the candidate (agent.MatchModelEffort); off,
// the whole argument is the model's name and there is never an effort.
func resolveModelArgs(snap agent.Snapshot, args string, shorthand bool) (id, effort string, err error) {
	if !shorthand {
		id, err = agent.MatchModel(snap, strings.TrimSpace(args))
		return id, "", err
	}
	return agent.MatchModelEffort(snap, args)
}

// effortNotAppliedMsg is `/model <id> <effort>` coming back with its model
// step landed and its effort not applied: note is the X4 note that says why
// (optionNotAppliedNote). Nothing failed — the model the user chose does not
// take that effort, or the session is no longer on it — so it is a note and
// never an error row.
type effortNotAppliedMsg struct {
	issued
	note string
	// landed is the model step's landing (modelLanded), applied first.
	landed modelLanded
}

// applyModelEffort is `/model <id> [effort]`: optimistic, and one model Set,
// the dialog's model step (applyModelStep) — which call moves the model is the
// session's to choose, and a refusal is never retried here. A refused model is
// revertModelMsg, as it always was. An answer the session could not read is
// not a refusal (agent.ErrBadCatalog): it is modelUnreadMsg, with no write
// after it, the effort included.
//
// The effort, when there is one, is a candidate until the model step has
// landed, and is then judged against the catalog the session installed for the
// model the command names (plan 025 design 5, runModelEffort) — never the
// catalog the session was on when the command was typed, which on a per-model
// catalog such as the unified grok build's is another model's, with its own
// effort option or none, under its own id and with its own values. The model the command names is the destination even
// when it is the one the session is already on, and whatever model the
// session reports back (X13).
func (m Model) applyModelEffort(id, effort string) (tea.Model, tea.Cmd) {
	if m.eng == nil {
		m.input.SetValue("")
		return m, nil
	}
	prev := m.snap.CurrentModel
	m.input.SetValue("")

	// One command per call the closure can make — the model and the effort —
	// minted here because the closure runs off this Update and may not touch
	// the model. An id that goes unused is simply a number nobody spent.
	eng, cmds, at, cfgAt := m.eng, m.nextCmds(2), m.modelRev, m.configRev
	// Optimistic: the status row shows id now, by the request's overlay, held
	// until the model step is refused, a newer change replaces it, or the fold
	// reaches what the step confirmed (plan 027 §3.13).
	m.applyGen++
	gen := m.applyGen
	m.requestModel(gen, cmds[0].Cause(), id)
	// The provider the effort step judges the catalog by (runModelEffort): its
	// local vocabulary, which says what an option is, taken from the mirror
	// here in the Update, since the closure may not read the model. So are
	// the session generation every answer carries and the backend epoch every
	// step is fenced by (§3.12): a step for this session never executes
	// against another, and an answer for it never lands on another.
	prov, iss, ctx := m.snap.Provider, m.issue(), dispatchCtx(m.eng)
	// Behind every chain of this client's issued before it and ahead of every
	// one issued after, its place taken here, in this Update (chainLock): a
	// dialog reopened on the model this command is switching to binds its steps
	// to that model, and must not read the session before this switch has
	// landed, whichever of the two commands the program starts first.
	return m, m.chains.take(func() tea.Msg {
		res, err := applyModelStep(ctx, eng, cmds[0], id)
		switch {
		case errors.Is(err, agent.ErrBadCatalog):
			// The agent may have switched, so there is no effort to judge: the
			// catalog it would be judged against is the one nobody could read.
			return modelUnreadMsg{issued: iss, gen: gen}
		case err != nil:
			return revertModelMsg{issued: iss, gen: gen, prev: prev, err: err, at: at}
		}
		// The model step's success reaches the reducer with its result
		// whatever the effort step then comes to (§3.13): /model with no
		// effort used to answer nothing at all.
		landed := modelLanded{set: true, gen: gen, cause: cmds[0].Cause(), at: at, res: res}
		if effort == "" {
			return modelSetMsg{issued: iss, landed: landed}
		}
		// Bound to the model the command names, never the one the session
		// reports back: id is canonical, off the model list (MatchModel), so
		// there is no alias to resolve, and a reported model that is not id is
		// a move installed before the setter read its outcome — adopted, it
		// would send the effort to a model nobody chose (plan 025 X13,
		// superseding X10 (a); astra r4 item 1). So the effort is stale.
		if res.Value != id {
			return effortNotAppliedMsg{issued: iss, note: optionNotAppliedNote("effort", id, effort, notAppliedStale), landed: landed}
		}
		// The effort step's own answer, carrying the model step's landing.
		return runModelEffort(ctx, iss, eng, prov, cmds[1], id, effort, landed, cfgAt)
	})
}

// runModelEffort is `/model`'s effort step, on a command's goroutine once the
// model step has landed on model: it reads the backend's settings and never the
// Model, which belongs to Update, and judges them by prov, the session's
// provider as the Update that dispatched the chain saw it.
//
// The candidate is judged against the catalog the session holds now, which the
// model step installed: that model's effort option, whatever its id (effort,
// reasoning_effort, reasoning — agent.EffortOption), and the value spelled as
// it offers it (agent.MatchEffortValue). This is the rule the dialog's chain
// re-resolves its effort step by once it has switched models (resolveOn, plan
// 025 X3), so the two paths agree about what a model takes. The change is sent
// bound to model (Setting.ForModel), so another client's model change landing
// after this read is refused by the engine rather than applied to a model the
// effort was never chosen for.
//
// What is not applied is a note (optionNotAppliedNote, X4): the session had
// moved on before the effort could be sent, or the engine refused it for that
// (engine.ErrStaleModel) — "the model changed"; the model has no effort, or
// the agent's answer no longer lists it (agent.ErrOptionGone) — "has no
// effort"; the model does not offer the value — "does not offer". Any other
// refusal is the error row it always was, and so is a settings read that
// failed (a socket backend's round trip; in process it cannot).
//
// ctx carries the epoch the chain was dispatched under, so each of the step's
// calls is refused before it is sent if the backend has moved to another
// session since (backend.ErrStaleEpoch, an error row like any failure), and
// every answer carries iss, the session generation, so one that lands after a
// replacement is dropped (§3.12).
//
// Every answer carries landed too, the model step's landing, applied first
// (§3.13: the model step's success reaches the reducer with its result
// whatever the effort step comes to). The effort's own overlay belongs to that
// step's request (landed.gen), and is judged from at, where the config
// section stood when the chain was dispatched.
func runModelEffort(ctx context.Context, iss issued, b backend.Backend, prov agent.ProviderInfo, cmd engine.Command, model, effort string, landed modelLanded, at uint64) tea.Msg {
	note := func(why notAppliedReason) tea.Msg {
		return effortNotAppliedMsg{issued: iss, note: optionNotAppliedNote("effort", model, effort, why), landed: landed}
	}
	set, err := b.Settings(ctx)
	if err != nil {
		return actionErrMsg{issued: iss, err: err, landed: landed}
	}
	snap := settingsSnapshot(set, prov)
	if snap.CurrentModel != model {
		// Moved again before the effort could be sent: the catalog read here is
		// some other model's, and judging the effort against it would say the
		// wrong thing about the model the user picked (X10 (b), X13).
		return note(notAppliedStale)
	}
	opt := agent.EffortOption(snap)
	if opt == nil {
		return note(notAppliedMissing)
	}
	value, ok := agent.MatchEffortValue(opt, effort)
	if !ok {
		return note(notAppliedUnoffered)
	}
	res, err := b.Set(ctx, cmd, engine.Setting{
		Kind: engine.SettingConfig, ID: opt.ID, Value: value, ForModel: model,
	})
	switch {
	case errors.Is(err, engine.ErrStaleModel):
		return note(notAppliedStale)
	case errors.Is(err, agent.ErrOptionGone):
		return note(notAppliedMissing)
	case err != nil:
		return actionErrMsg{issued: iss, err: err, landed: landed}
	}
	// The success, with its result, for the effort's overlay (§3.13).
	return effortSetMsg{issued: iss, cause: cmd.Cause(), id: opt.ID, at: at, res: res, landed: landed}
}

// acceptSlash puts row i into the draft: only the token under the cursor is
// replaced, with "/name " — and the trailing space is what ends the token, so
// the menu closes by the rule in slashToken rather than by a flag.
//
// A space already following the token is absorbed rather than doubled, so
// accepting inside "/gau  more" yields "/gauntlet  more"; only a space, because
// a tab or the newline that ends a line is structure the draft meant to have.
// An out-of-range i is a no-op: the list can shrink under an open menu between
// the frame that drew it and the key that accepts.
func (m Model) acceptSlash(i int) Model {
	items := m.filteredSlash()
	if i < 0 || i >= len(items) {
		return m
	}
	return m.acceptSlashRow(items[i])
}

// acceptSlashRow is acceptSlash for the row it, wherever it came from.
func (m Model) acceptSlashRow(it slashItem) Model {
	value := m.input.Value()
	start, end, typed, ok := slashToken(value, m.composerCursorOffset())
	if !ok {
		return m
	}
	if end < len(value) && value[end] == ' ' {
		end++
	}
	ins := "/" + slashAcceptName(it, typed) + " "
	next := value[:start] + ins + value[end:]
	m.input.SetValue(next)
	m.setComposerCursor(next, start+len(ins))
	m.slashSel, m.slashTop = 0, 0
	return m
}

// slashAcceptName is the spelling an accept writes: the row's displayed name,
// unless the row is one craze owns and the token already carries a colon. The
// colon is the user saying "I want the plugin path", and it is the only signal
// there is — the row means the same entry either way. A row craze does not own
// always inserts its name, colon or not, so grok's advertised codex:review
// completes from /codex: exactly as it did before plugins existed.
func slashAcceptName(it slashItem, typed string) string {
	if alias := it.qualifiedAlias(); alias != "" && strings.ContainsRune(typed, ':') {
		return alias
	}
	return it.Name
}

// resetSlash forgets the menu's state along with the draft it belonged to: the
// selection, the window, and the token Esc hid. A draft that has been sent,
// queued, interjected, run as a builtin or swapped out for a queued row is
// gone, and nothing about the menu it opened should outlive it — least of all
// a hide that would silence the same token typed into the next draft.
func (m *Model) resetSlash() {
	m.slashSel, m.slashTop = 0, 0
	m.slashKey, m.slashHideKey = "", ""
}

// syncSlash re-finds the menu's selection and window against the rows this
// frame will draw, for the same reason syncQueue and syncAgents do: the row
// count is only settled in relayout, and the catalog can be replaced under an
// open menu by an available_commands_update or a capability change.
//
// The selection moves in the key handler; the window follows here. That is
// what keeps a resize after scrolling, and the keystroke that opened the menu
// on a frame that had granted it nothing, from leaving the selection off
// screen — and a click can only ever land on a row that was drawn.
func (m *Model) syncSlash() {
	key := ""
	if start, _, name, ok := slashToken(m.input.Value(), m.composerCursorOffset()); ok {
		key = slashTokenKey(start, name)
	}
	if key != m.slashKey {
		// A new token is a new list: typing, pasting and cursor motion all
		// land here, so there is one place the selection restarts from.
		m.slashKey = key
		m.slashSel, m.slashTop = 0, 0
	}
	items := m.filteredSlash()
	granted := m.slashRowsFor(items)
	if granted <= 0 {
		// Nothing is drawn, so there is no window to hold. An empty list can
		// only grant zero rows, so this is also the no-matches case, and the
		// selection is settled again the next time the band has rows.
		m.slashTop = 0
		return
	}
	m.slashSel = min(max(m.slashSel, 0), len(items)-1)
	m.slashTop = min(max(m.slashTop, 0), max(0, len(items)-granted))
	if m.slashSel < m.slashTop {
		m.slashTop = m.slashSel
	}
	if m.slashSel >= m.slashTop+granted {
		m.slashTop = m.slashSel - granted + 1
	}
}

// ------------------------------------------------------------------ the band

// overlayView is the slash menu, the one overlay that still draws as a band
// under the transcript; the layout crops it rather than letting it squeeze the
// transcript away. The pickers left it in V3 and help left it here: a dialog is
// a layer over the transcript, not a band under it.
//
// A card outranks it (§3.11): the menu it did not close is suspended — kept in
// state, not drawn — until it has been answered. So does a dialog, which is a
// layer over the transcript and used to leave this band drawn under it. Both
// live in slashMenuOpen, so the band and the keys agree on when it is up.
func (m Model) overlayView(lay frameLayout) string {
	if !m.slashMenuOpen() {
		return ""
	}
	return m.slashMenuView(lay)
}

// overlayRows is the band's natural height, computed rather than rendered:
// the layout asks for it before the view exists, and measuring a string to
// learn a number the list already knows is one more place for the two to
// disagree.
func (m Model) overlayRows() int { return m.overlayRowsFor(m.filteredSlash()) }

// overlayRowsFor is overlayRows for a caller that already holds the matches.
func (m Model) overlayRowsFor(items []slashItem) int {
	if !m.slashMenuOpen() {
		return 0
	}
	return min(slashMaxRows, len(items))
}

// slashMenuView draws the window, not the list: only [slashTop, slashTop+n) of
// the matches, where n is what the layout granted. The selection is not
// clamped here — syncSlash settled it against these same rows in relayout — so
// what is drawn and what a key or a click selects cannot drift apart. The
// window is, because View recomputes lay on a bare resize and that layout is
// not the one syncSlash saw.
//
// The window arithmetic stays here, as it does in queueRowsView and
// agentRowsView: the row is handed the decisions it draws — which item, whether
// it is selected, its scroll mark — and never the window they came from.
func (m Model) slashMenuView(lay frameLayout) string {
	items := m.filteredSlash()
	granted := min(lay.Region(regionOverlay).Height(), len(items))
	if granted <= 0 {
		return ""
	}
	top := min(max(m.slashTop, 0), len(items)-granted)
	// The first row's mark is the widest this frame has: it is the only one
	// carrying the count. The column yields to it rather than the other way
	// round — at the 40-column minimum a 28-cell name would otherwise leave
	// dialogTagSeg no room for the separating space and the mark would vanish
	// silently, which is the one thing on the row the user cannot re-derive.
	markW := lipgloss.Width(slashMark(top, top, granted, len(items), m.slashSel))
	nameW := slashNameWidth(items)
	if markW > 0 {
		nameW = min(nameW, max(1, m.width-len(agentGutterBlank)-markW-1))
	}
	rows := make([]string, 0, granted)
	for i := top; i < top+granted; i++ {
		mark := slashMark(i, top, granted, len(items), m.slashSel)
		rows = append(rows, m.slashRow(items[i], mark, i == m.slashSel, nameW))
	}
	return strings.Join(rows, "\n")
}

// slashNameWidth is the name column, measured over every match rather than the
// eight on screen: a column that re-measured itself per window would shuffle
// the descriptions sideways on each ↓, which is exactly the jitter pin 4 exists
// to prevent. slashNameCap keeps one pathological name from eating the row —
// past it the name is clamped and only that row loses its tail.
func slashNameWidth(items []slashItem) int {
	w := 0
	for _, it := range items {
		w = max(w, lipgloss.Width("/"+it.Name))
	}
	return min(w, slashNameCap)
}

// slashRow is one menu row, built like the queue's and the sub-agent rows it
// sits beside: the house gutter mark naming the selected row, the name in its
// fixed column, two spaces, and the description clamped to whatever is left.
// The scroll mark's cells are reserved before the description is clamped, the
// way queueRow reserves its action strip, so the two can never overlap; the
// mark itself is right-aligned by dialogTagSeg, the same right edge helpRow and
// the dialog lists ride.
//
// The name is clamped and then padded, which is not one step too many:
// clampWidth can land a cell short of the column when a wide rune cannot be
// split beside the ellipsis, and padRow returns an over-wide string unpadded,
// so only the pair guarantees exactly nameW cells — which is the whole point of
// a column measured over every match.
//
// labeledDesc was sanitised at catalog time, so an advertised description with
// a newline in it is already one line by the time it gets here — the row owes
// the band exactly one physical line and nothing downstream re-splits it.
func (m Model) slashRow(it slashItem, mark string, selected bool, nameW int) string {
	gutter := seg{agentGutterBlank, styleFG(m.theme.Dim)}
	fg := m.theme.Dim
	if selected {
		gutter = seg{agentGutterMark, styleFG(m.theme.Accent)}
		fg = m.theme.Accent
	}
	markW := 0
	if mark != "" {
		// One cell of separation, so a count never abuts the description.
		// dialogTagSeg folds that cell into its own padding.
		markW = lipgloss.Width(mark) + 1
	}
	used := len(agentGutterBlank) + nameW
	desc := ""
	if avail := m.width - used - 2 - markW; avail >= 1 {
		desc = clampWidth(it.labeledDesc(), avail)
	}
	segs := []seg{gutter, {padRow(clampWidth("/"+it.Name, nameW), nameW), styleFG(fg)}}
	if desc != "" {
		segs = append(segs, seg{"  " + desc, styleFG(fg)})
		used += 2 + lipgloss.Width(desc)
	}
	return renderSegs(m.width, append(segs, m.dialogTagSeg(used, mark, m.width))...)
}

// slashMark is the row's scroll mark: the position count on the first row, an
// ▲ after it when the window has scrolled off the top, and a ▼ on the last row
// when there is more below. The arrows are dialogScrollTag's — the house rule
// for a windowed list, in window-relative coordinates, which is why i loses its
// top here. A list that fits gets none of it: there is nothing to say, and the
// marks would only cost the descriptions cells.
//
// A band granted a single row is both first and last, and there k/n already
// says whether anything is above it or below it, so it carries the count alone
// (§3.4).
func slashMark(i, top, granted, n, sel int) string {
	if n <= granted {
		return ""
	}
	tag := dialogScrollTag(i-top, top, granted, n)
	if i != top {
		return tag
	}
	count := fmt.Sprintf("%d/%d", sel+1, n)
	if granted > 1 && tag != "" {
		count += " " + tag
	}
	return count
}
