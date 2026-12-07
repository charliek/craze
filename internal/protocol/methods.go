package protocol

import "slices"

// The methods of protocol 1 (plan 027 §3.3's table), exactly as a client
// spells them.
const (
	MethodHello             = "hello"
	MethodSessionsList      = "sessions.list"
	MethodSessionsSubscribe = "sessions.subscribe"
	MethodSessionConnect    = "session.connect"
	MethodSessionAttach     = "session.attach"
	MethodSessionDetach     = "session.detach"
	MethodSessionState      = "session.state"
	MethodSessionSnapshot   = "session.snapshot"
	MethodSessionSync       = "session.sync"
	MethodSessionPrompt     = "session.prompt"
	MethodSessionCancel     = "session.cancel"
	MethodSessionDisarm     = "session.disarm"
	MethodQueueAdd          = "session.queue.add"
	MethodQueueEdit         = "session.queue.edit"
	MethodQueueRemove       = "session.queue.remove"
	MethodQueueClear        = "session.queue.clear"
	MethodSessionSet        = "session.set"
	MethodSessionSetTitle   = "session.setTitle"
	MethodSubagentCancel    = "session.subagent.cancel"
	MethodSessionStop       = "session.stop"
	MethodAsksList          = "asks.list"
	MethodAsksGet           = "asks.get"
	MethodAsksAnswer        = "asks.answer"
)

// MethodModelsRefresh is plan 034's (§3.4, Q17): a native session takes up
// the models funded since it opened — a key saved, the ChatGPT plan signed in
// to or out of — without a turn. It is session-scoped and not mutating (no
// commandId, no receipt: a resend asks again), and a host serves it where the
// session capability modelsRefresh is true, answering it
// models_refresh_unsupported otherwise.
const MethodModelsRefresh = "session.models.refresh"

// MethodSessionAside and MethodSessionAsideCancel are plan 040's (§3.2): a
// side question (/btw) answered from the session's context, its answer
// streamed as aside notifications to the connection that asked and whole in
// the reply, nothing journaled and nothing in the session's history; and its
// cancel, by the client-minted asideId, on the same connection. Both are
// session-scoped and not mutating (no commandId, no receipt), and a host
// serves them where the session capability aside is true, answering them
// aside_unsupported otherwise.
const (
	MethodSessionAside       = "session.aside"
	MethodSessionAsideCancel = "session.aside.cancel"
)

// MethodSessionCreate is the hub's (plan 032 §3.10, P5): it starts a session
// in a new host and answers once the session has started. It is neither
// session-scoped — the session does not exist yet — nor mutating: the hub
// mints no client ids and keeps no command receipts, and its idempotency is
// the params' own requestId. A host answers it like session.connect:
// unsupported, reason hub_only (plan 027 X6); the connection capability
// sessionCreate says a hub serves it.
const MethodSessionCreate = "session.create"

// MethodSessionsCreateOptions is the hub's (plan 036 §3.4, decision 1): what
// a session.create can start on this machine — the agent providers with
// their availability, the default provider, the recent directories — before
// any session exists. It takes nothing, and it is neither session-scoped (an
// endpoint-level sessions.* method) nor mutating: a read. A host answers it
// unsupported, reason hub_only, as session.create; the connection capability
// createOptions says a hub serves it, and a hub given no answer to it refuses
// it unsupported, reason unsupported.
const MethodSessionsCreateOptions = "sessions.createOptions"

// MethodSessionsSaved is the hub's (plan 046 B2): the saved sessions — the
// hub's session index's sessions that no running host serves, as the session
// list chooses its saved rows — each with the id that reopens it. It is
// neither session-scoped (an endpoint-level sessions.* method) nor mutating:
// a read. A host answers it unsupported, reason hub_only, as
// sessions.createOptions; a hub given no answer to it, and one from before
// it, refuses it unsupported (reason unsupported, or unknown_method).
const MethodSessionsSaved = "sessions.saved"

// MethodSessionReopen is the hub's (plan 046 B3): "ensure this saved session
// is running" — the session a sessions.saved id names joined where a host
// serves it already, or loaded in a host the hub spawns (craze serve --load),
// answered once its start is done. Like session.create it is neither
// session-scoped (it names a saved session, not a served one) nor mutating
// (no commandId: its retry safety is by session — at most one host serves a
// session, its claim's — not by a command id). A host answers it unsupported,
// reason hub_only; the connection capability reopen says a hub serves it and
// sessions.saved both, and a hub given no way to resolve one, and one from
// before it, refuses it unsupported (reason unsupported, or unknown_method).
const MethodSessionReopen = "session.reopen"

// The notifications (plan 027 §3.3; plan 032 §3.6; plan 040 §3.2). Each
// carries its subscription id — an attachment's, from a host, or the roster
// subscription's, from the hub — or, for aside, its aside id.
const (
	// NotifyEvent is one committed event: {subscription, seq, event}, event
	// being the record's body in the lossless codec, verbatim.
	NotifyEvent = "event"
	// NotifySynchronized says the stream has delivered through the attach's
	// cutoff: shed's Ready for the stream (§3.4).
	NotifySynchronized = "synchronized"
	// NotifyReady says the session's start has completed or failed, once, on
	// an attachment made before readiness, with the final info document.
	NotifyReady = "ready"
	// NotifyReset ends the subscription, with its reason (ResetReason); the
	// client re-attaches or, for session_closed and session_replaced, is
	// done with this connection. The hub's roster subscription ends with one
	// too: slow_consumer, omitted (the roster's completeness changed:
	// subscribe again), or hub_closing.
	NotifyReset = "reset"
	// NotifyPresence is how many clients are attached to the session now:
	// {subscription, attached} (PresenceParams; plan 032 §3.14, SF-64). A
	// host whose session capability presence is true sends it on each
	// attachment once its synchronized is out, and again on every change,
	// at most two a second; it is never sequenced or journalled.
	NotifyPresence = "presence"
	// NotifyRoster is the hub's roster subscription's net change since the
	// subscriber's last cursor: {subscription, epoch, cursor, upserts,
	// removes} (RosterParams; plan 032 §3.6). Only the hub sends it.
	NotifyRoster = "roster"
	// NotifyAside is the next piece of a side question's answer:
	// {asideId, seq, text} (AsideNoticeParams; plan 040 §3.2). A host sends
	// it only on the connection that asked session.aside, seq counting from 1
	// per aside, each at most AsideNoticeMax bytes of text, every one before
	// that aside's reply; it carries no subscription and is never sequenced or
	// journaled. The reply's text is the whole answer all the same: a client
	// may drop the notices, and drops those of an aside it stopped waiting for.
	NotifyAside = "aside"
)

// MethodInfo is one method's place on the wire.
type MethodInfo struct {
	// Name is the method, as a client sends it.
	Name string
	// Mutating says its params carry commandId (SF-12): a canonical positive
	// decimal string, per client, counted from 1. Resending a mutating
	// method's same commandId is how a client asks "did it happen?".
	Mutating bool
	// SessionScoped says its params carry sessionId, the durable craze
	// session id (SD-22), at params.sessionId: every method but hello,
	// sessions.* and session.create (whose session does not exist yet). The
	// hub serves one of them, session.connect — the splice that hands the
	// connection to the session's host — and refuses every other
	// unsupported, reason host_only: it routes by splicing, never method by
	// method (plan 032 §3.6, SQ14).
	SessionScoped bool
	// Tolerant says the host ignores params fields it does not know. Only
	// hello is (§3.2); every other method refuses one, reason unknown_field.
	Tolerant bool
	// HostUnsupported is the reason a host that does not serve the method
	// answers it unsupported, whatever its params, and "" for a method every
	// host serves. The method is the hub's (sessions.subscribe,
	// roster_unsupported: rosterSubscribe is false; session.connect,
	// session.create, sessions.createOptions, sessions.saved and
	// session.reopen, hub_only, X6) — which no host serves — or one a host serves only where
	// Capability says so (session.stop, stop_unsupported;
	// session.models.refresh, models_refresh_unsupported; session.aside and
	// session.aside.cancel, aside_unsupported). Such a method's schema is
	// protocol 1's all the same.
	HostUnsupported Reason
	// Capability, when set, is the session capability (its wire name) whose
	// true says a host serves the method (plan 030 §3.6a): a host whose
	// capability is false answers HostUnsupported, one whose capability is
	// true serves it. session.stop's is stop — true on every `craze serve`,
	// false on a TUI-hosted session and on an older host;
	// session.models.refresh's is modelsRefresh — true for a native session,
	// whoever hosts it, absent for an ACP session and on an older host (plan
	// 034 §3.4); session.aside's and session.aside.cancel's is aside — true
	// for a native or grok session, absent for every other provider's and on
	// an older host (plan 040 §3.2). "" for a method whose HostUnsupported, if any,
	// holds on every host.
	Capability string
}

// CapabilityStop is the session capability that says a host serves
// session.stop (MethodInfo.Capability; SessionCapabilities.Stop's wire name).
const CapabilityStop = "stop"

// CapabilityModelsRefresh is the session capability that says a host serves
// session.models.refresh (plan 034 §3.4; SessionCapabilities.ModelsRefresh's
// wire name): true for a native session, and absent — false — for an ACP
// session and on an older host.
const CapabilityModelsRefresh = "modelsRefresh"

// CapabilityAside is the session capability that says a host serves
// session.aside and session.aside.cancel (plan 040 §3.2;
// SessionCapabilities.Aside's wire name): true for a native or grok
// session, and absent — false — for every other provider's and on an older
// host.
const CapabilityAside = "aside"

var methods = []MethodInfo{
	{Name: MethodHello, Tolerant: true},
	{Name: MethodSessionsList},
	{Name: MethodSessionsSubscribe, HostUnsupported: ReasonRosterUnsupported},
	{Name: MethodSessionConnect, SessionScoped: true, HostUnsupported: ReasonHubOnly},
	{Name: MethodSessionAttach, SessionScoped: true},
	{Name: MethodSessionDetach, SessionScoped: true},
	{Name: MethodSessionState, SessionScoped: true},
	{Name: MethodSessionSnapshot, SessionScoped: true},
	{Name: MethodSessionSync, SessionScoped: true},
	{Name: MethodSessionPrompt, SessionScoped: true, Mutating: true},
	{Name: MethodSessionCancel, SessionScoped: true, Mutating: true},
	{Name: MethodSessionDisarm, SessionScoped: true, Mutating: true},
	{Name: MethodQueueAdd, SessionScoped: true, Mutating: true},
	{Name: MethodQueueEdit, SessionScoped: true, Mutating: true},
	{Name: MethodQueueRemove, SessionScoped: true, Mutating: true},
	{Name: MethodQueueClear, SessionScoped: true, Mutating: true},
	{Name: MethodSessionSet, SessionScoped: true, Mutating: true},
	{Name: MethodSessionSetTitle, SessionScoped: true, Mutating: true},
	{Name: MethodSubagentCancel, SessionScoped: true, Mutating: true},
	{Name: MethodSessionStop, SessionScoped: true, Mutating: true, HostUnsupported: ReasonStopUnsupported, Capability: CapabilityStop},
	{Name: MethodModelsRefresh, SessionScoped: true, HostUnsupported: ReasonModelsRefreshUnsupported, Capability: CapabilityModelsRefresh},
	{Name: MethodSessionAside, SessionScoped: true, HostUnsupported: ReasonAsideUnsupported, Capability: CapabilityAside},
	{Name: MethodSessionAsideCancel, SessionScoped: true, HostUnsupported: ReasonAsideUnsupported, Capability: CapabilityAside},
	{Name: MethodAsksList, SessionScoped: true},
	{Name: MethodAsksGet, SessionScoped: true},
	{Name: MethodAsksAnswer, SessionScoped: true, Mutating: true},
	{Name: MethodSessionCreate, HostUnsupported: ReasonHubOnly},
	{Name: MethodSessionsCreateOptions, HostUnsupported: ReasonHubOnly},
	{Name: MethodSessionsSaved, HostUnsupported: ReasonHubOnly},
	{Name: MethodSessionReopen, HostUnsupported: ReasonHubOnly},
}

// Methods is every method protocol 1 names, in §3.3's order, the hub's
// session.create, sessions.createOptions, sessions.saved and session.reopen
// last.
func Methods() []MethodInfo { return slices.Clone(methods) }

// Method is name's place on the wire, and false for a name protocol 1 does
// not know — which a host answers -32601, unsupported, reason
// unknown_method.
func Method(name string) (MethodInfo, bool) {
	for _, m := range methods {
		if m.Name == name {
			return m, true
		}
	}
	return MethodInfo{}, false
}

var notifications = []string{NotifyEvent, NotifySynchronized, NotifyReady, NotifyReset, NotifyPresence, NotifyRoster, NotifyAside}

// Notifications is every notification protocol 1 names: a host's, in §3.3's
// order and then presence (plan 032 §3.14), then the hub's roster, then a
// host's aside (plan 040 §3.2).
func Notifications() []string { return slices.Clone(notifications) }
