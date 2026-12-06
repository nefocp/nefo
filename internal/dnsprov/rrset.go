package dnsprov

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Some providers keep record sets (every record of one name and type,
// with one TTL) instead of single records: Route 53, Hetzner and Gandi.
// rrsetProvider maps the panel's records onto them: a record is one value
// of a set, identified by RRSetID; adding a record adds a value to its set,
// and deleting one removes only that value.

// RRSet is a record set. Values are in zone-file form (see ZoneValue).
type RRSet struct {
	Name   string // the full name, without the final dot
	Type   string
	TTL    int
	Values []string
}

// rrsetAPI is what a record-set provider implements.
type rrsetAPI interface {
	verify(ctx context.Context) error
	zones(ctx context.Context) ([]Zone, error)
	// sets lists the zone's record sets: all, or those of one full name.
	// more reports that the zone has more than were listed.
	sets(ctx context.Context, z Zone, name string) (sets []RRSet, more bool, err error)
	// put creates the set (old == nil) or replaces old with set.
	put(ctx context.Context, z Zone, set RRSet, old *RRSet) error
	// remove deletes the set.
	remove(ctx context.Context, z Zone, set RRSet) error
}

type rrsetProvider struct {
	api  rrsetAPI
	name string // the provider's name, for errors
	// defaultTTL is the TTL for "automatic", minTTL the shortest the
	// provider accepts.
	defaultTTL, minTTL int
}

// setLocks serialize the read-change-write of a zone's record sets inside
// this process, so two changes at the same moment (DNS-01 and the DNS page)
// don't lose a value.
var setLocks sync.Map // provider name + zone ID → *sync.Mutex

func (p *rrsetProvider) lock(z Zone) func() {
	mu, _ := setLocks.LoadOrStore(p.name+"|"+z.ID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

func (p *rrsetProvider) Verify(ctx context.Context) error          { return p.api.verify(ctx) }
func (p *rrsetProvider) Zones(ctx context.Context) ([]Zone, error) { return p.api.zones(ctx) }

func (p *rrsetProvider) Records(ctx context.Context, z Zone, name string) ([]Record, bool, error) {
	sets, more, err := p.api.sets(ctx, z, name)
	if err != nil {
		return nil, false, err
	}
	recs := []Record{}
	for _, s := range sets {
		for _, v := range s.Values {
			if len(recs) >= MaxRecords {
				return recs, true, nil
			}
			recs = append(recs, setRecord(s, v))
		}
	}
	return recs, more, nil
}

func setRecord(s RRSet, value string) Record {
	r := ParseZoneValue(s.Name, s.Type, value)
	r.TTL = s.TTL
	r.ID = RRSetID(r.Name, r.Type, recordKey(r))
	return r
}

// recordKey is the part of a record its made-up ID is computed from.
func recordKey(r Record) string {
	switch r.Type {
	case "MX":
		if r.Priority != nil {
			return fmt.Sprintf("%d %s", *r.Priority, Fqdn(r.Content))
		}
	case "TXT":
		return TXTText(r.Content)
	}
	return strings.ToLower(r.Content)
}

// set returns the record set of a name and type, or nil.
func (p *rrsetProvider) set(ctx context.Context, z Zone, name, typ string) (*RRSet, error) {
	sets, _, err := p.api.sets(ctx, z, name)
	if err != nil {
		return nil, err
	}
	for _, s := range sets {
		if Fqdn(s.Name) == Fqdn(name) && strings.EqualFold(s.Type, typ) {
			s.Values = slices.Clone(s.Values)
			return &s, nil
		}
	}
	return nil, nil
}

func (p *rrsetProvider) ttl(t int) int {
	if t <= 1 {
		return p.defaultTTL
	}
	return max(t, p.minTTL)
}

// indexOf finds the value of a set that is the record with this ID.
func indexOf(s *RRSet, id string) int {
	for i, v := range s.Values {
		if setRecord(*s, v).ID == id {
			return i
		}
	}
	return -1
}

func (p *rrsetProvider) Create(ctx context.Context, z Zone, s Spec) (*Record, error) {
	defer p.lock(z)()
	old, err := p.set(ctx, z, s.Name, s.Type)
	if err != nil {
		return nil, err
	}
	value := ZoneValue(s)
	set := RRSet{Name: Fqdn(s.Name), Type: s.Type, TTL: p.ttl(s.TTL), Values: []string{value}}
	if old != nil {
		if s.Type == "CNAME" {
			return nil, &Error{Provider: p.name, Status: 400, Text: s.Name + " already has a CNAME record"}
		}
		set.Values = old.Values
		if s.TTL <= 1 {
			set.TTL = old.TTL // the set keeps its TTL
		}
		rec := setRecord(set, value)
		if indexOf(old, rec.ID) < 0 {
			set.Values = append(set.Values, value)
		}
	}
	if err := p.api.put(ctx, z, set, old); err != nil {
		return nil, err
	}
	rec := setRecord(set, value)
	return &rec, nil
}

func (p *rrsetProvider) Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error) {
	if Fqdn(s.Name) != Fqdn(old.Name) {
		// Another name is another set: add the new record, then remove
		// the old one.
		rec, err := p.Create(ctx, z, s)
		if err != nil {
			return nil, err
		}
		return rec, p.Delete(ctx, z, old)
	}
	defer p.lock(z)()
	cur, err := p.set(ctx, z, old.Name, old.Type)
	if err != nil {
		return nil, err
	}
	i := -1
	if cur != nil {
		i = indexOf(cur, old.ID)
	}
	if i < 0 {
		return nil, &Error{Provider: p.name, Status: 404, Kind: ErrNotFound, Text: "the record does not exist any more"}
	}
	value := ZoneValue(s)
	set := RRSet{Name: cur.Name, Type: cur.Type, TTL: p.ttl(s.TTL), Values: slices.Clone(cur.Values)}
	if s.TTL <= 1 {
		set.TTL = cur.TTL
	}
	set.Values[i] = value
	set.Values = dedupe(set)
	if err := p.api.put(ctx, z, set, cur); err != nil {
		return nil, err
	}
	rec := setRecord(set, value)
	return &rec, nil
}

func (p *rrsetProvider) Delete(ctx context.Context, z Zone, old Record) error {
	defer p.lock(z)()
	cur, err := p.set(ctx, z, old.Name, old.Type)
	if err != nil {
		return err
	}
	i := -1
	if cur != nil {
		i = indexOf(cur, old.ID)
	}
	if i < 0 {
		return &Error{Provider: p.name, Status: 404, Kind: ErrNotFound, Text: "the record does not exist any more"}
	}
	if len(cur.Values) == 1 {
		return p.api.remove(ctx, z, *cur)
	}
	set := *cur
	set.Values = slices.Delete(slices.Clone(cur.Values), i, i+1)
	return p.api.put(ctx, z, set, cur)
}

// dedupe drops values that are the same record twice.
func dedupe(s RRSet) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range s.Values {
		id := setRecord(s, v).ID
		if !seen[id] {
			seen[id] = true
			out = append(out, v)
		}
	}
	return out
}

// sortSets orders record sets by name and type, for stable lists.
func sortSets(sets []RRSet) {
	sort.SliceStable(sets, func(i, j int) bool {
		if sets[i].Name != sets[j].Name {
			return sets[i].Name < sets[j].Name
		}
		return sets[i].Type < sets[j].Type
	})
}
