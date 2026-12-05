package seccheck

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// The database check: stored procedures, functions, triggers, events and
// views of the panel's MariaDB/MySQL databases that run as an account
// outside their database, usually root@localhost, as imports made with
// Nefo 0.24.1 or older left them (see database.ForeignDefiners). A
// website's user can call them, and through them reach every other
// database. The Databases page lists them and changes the definer of
// those it can (Facts.Definers comes from there too).

// Definer is such an object.
type Definer struct {
	DB      string
	Kind    string // procedure, function, trigger, event, view
	Name    string
	Definer string // user@host
	// Manual: the panel leaves it to the administrator (see the docs).
	Manual bool
}

// The check runs last; its English title is for alerts.
func init() {
	checks = append(checks, check{"db_definers", checkDefiners})
	titles["db_foreign_definer"] = "{n} stored programs or views of database {db} run as another account"
}

// definerExamples is how many objects a finding names.
const definerExamples = 5

func checkDefiners(c *runner) ([]Finding, bool) {
	if c.f.Definers == nil {
		return nil, false // no MariaDB or MySQL server running
	}
	by := map[string][]Definer{}
	for _, d := range c.f.Definers {
		by[d.DB] = append(by[d.DB], d)
	}
	dbs := make([]string, 0, len(by))
	for db := range by {
		dbs = append(dbs, db)
	}
	sort.Strings(dbs)
	var out []Finding
	for _, db := range dbs {
		objs := by[db]
		names := make([]string, len(objs))
		manual := 0
		for i, o := range objs {
			names[i] = o.Kind + " " + o.Name + " (" + o.Definer + ")"
			if o.Manual {
				manual++
			}
		}
		sort.Strings(names)
		f := finding("db_foreign_definer:"+db, "db_foreign_definer", Warning, page("databases", "definers", "1"),
			"db", db, "n", itoa(len(objs)), "objects", list(names, definerExamples))
		// Every object counts for the hash: a new one brings back an
		// accepted finding.
		f.Params["all"] = shortHash(strings.Join(names, "\n"))
		f.Extra = map[string]string{"manual": itoa(manual)}
		out = append(out, f)
	}
	return out, true
}

// shortHash fingerprints a list for a finding's hash.
func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}
