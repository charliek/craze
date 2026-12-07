// Package retired is the one table of provider ids craze no longer has (plan
// 060 A2). Every site that names a provider by id — the CLI's --provider and
// its config/env default, the hub's session.create, the session index's exact
// lookups, routing — consults Lookup before it says "unknown", so a retired id
// is explained the same way everywhere and resolves to its successor on every
// default path.
//
// It is a leaf: it imports nothing, so any package may read it.
package retired

// Provider is what became of a retired provider id: the provider that took
// its place; the note that says so, a sentence a refusal appends after its
// own words; and its gist, the note's first clause, which the warning a
// default path prints before it goes on with the successor.
type Provider struct {
	ID        string
	Successor string
	Note      string
	Gist      string
}

// table is every retired provider id.
var table = []Provider{
	{
		ID:        "cursor",
		Successor: "grok",
		Note:      "Cursor's models now run on grok: --provider grok --model composer-2.5",
		Gist:      "Cursor's models now run on grok",
	},
}

// Lookup reports what became of id when it is a retired provider id. Ids are
// lowercase-exact, as the provider registry's are.
func Lookup(id string) (Provider, bool) {
	for _, p := range table {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// Note is Lookup's note alone: "" for an id that is not retired.
func Note(id string) string {
	p, _ := Lookup(id)
	return p.Note
}

// Warning is the line a default path prints when the provider it was given
// (from source: "config.toml", "CRAZE_PROVIDER") is retired, before it goes
// on with the successor; "" for an id that is not retired. It carries no
// "craze: " prefix: the caller adds its own.
func Warning(id, source string) string {
	p, ok := Lookup(id)
	if !ok {
		return ""
	}
	return `provider "` + p.ID + `" (` + source + `) is retired — ` + p.Gist + `; using ` + p.Successor +
		`. Set provider = "` + p.Successor + `" or pick one with /provider.`
}
