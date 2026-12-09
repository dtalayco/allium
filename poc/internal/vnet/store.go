package vnet

// The Store holds what the controller Intends: the Virtual Networks
// it holds, the plan waiting for each one's apply, and the record of
// what the last apply did (issue #48). It is in-memory: the POC keeps
// no persistence, and a controller restart forgets what it wrote.
// Verification then judges the switch against the intent alone
// (verify.go), which is why a whole match without history reads as
// applied.

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dtalayco/allium/poc/internal/model"
)

// Entry is one Virtual Network's record in the Store.
type Entry struct {
	// VN is the Intended State as stored: the allocated VLAN ID and
	// the addresses the create took, so the delete can put them back.
	VN model.VirtualNetwork

	// Pending is the plan waiting for POST apply, and PendingDelete
	// says whether applying it removes the network. Nil when there
	// is nothing to apply.
	Pending       *Plan
	PendingDelete bool

	// Results is the last apply that reached the switch's per-step
	// results, nil before the first. Verify reads them to tell a
	// stopped apply's leftover from a hand change.
	Results []StepResult

	// ApplyErr is why the last apply attempt never reached the
	// switch: the plan stays pending, ready to retry.
	ApplyErr string

	// Applying is set while an apply runs: a second apply reports a
	// conflict rather than writing the plan twice.
	Applying bool

	// Status and Diffs are the latest verification's outcome.
	// VerifyErr says why the latest verification could not read the
	// switch; the status then holds from the last one that could.
	Status    Status
	Diffs     []Diff
	VerifyErr string

	// UpdatedAt is when the entry's intent or record last changed.
	// A verification poll that changes nothing does not move it.
	UpdatedAt time.Time
}

// Store holds Virtual Network entries. It is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	entries map[string]*Entry
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{entries: map[string]*Entry{}}
}

// Get returns the entry named, and whether the Store holds it.
func (s *Store) Get(name string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[name]
	if !ok {
		return Entry{}, false
	}
	return *e, true
}

// List returns every entry, sorted by name.
func (s *Store) List() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b Entry) int {
		return strings.Compare(a.VN.Name, b.VN.Name)
	})
	return out
}

// Put stores a copy of e under its name, replacing any entry there.
func (s *Store) Put(e Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := e
	s.entries[e.VN.Name] = &c
}

// Create stores a new entry, refusing when the name or the VLAN ID is
// already taken — both checked under the one lock the store takes, so
// two concurrent creates cannot pass the checks together and
// overwrite each other or land on the same VLAN (review round 1, F9).
func (s *Store) Create(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[e.VN.Name]; ok {
		return fmt.Errorf("a Virtual Network named %s already exists", e.VN.Name)
	}
	if e.VN.VLANID != 0 {
		for _, o := range s.entries {
			if o.VN.Device == e.VN.Device && o.VN.VLANID == e.VN.VLANID {
				return fmt.Errorf("VLAN ID %d is already taken on %s by %q", e.VN.VLANID, e.VN.Device, o.VN.Name)
			}
		}
	}
	c := e
	s.entries[e.VN.Name] = &c
	return nil
}

// Remove deletes the entry named, reporting whether it was there.
func (s *Store) Remove(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.entries[name]
	delete(s.entries, name)
	return ok
}

// BeginApply copies the entry named out for applying and marks it
// applying. It reports false when the Store holds no such entry, the
// entry has no pending plan, or an apply is already running.
func (s *Store) BeginApply(name string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[name]
	if !ok || e.Pending == nil || e.Applying {
		return Entry{}, false
	}
	e.Applying = true
	return *e, true
}

// FinishApply records how an apply ended. removed says the apply's
// delete landed whole and the entry goes; applyErr says the attempt
// never reached the switch, so the plan stays pending and the error
// is recorded for a retry. Otherwise the plan is consumed and the
// results become the entry's record.
func (s *Store) FinishApply(name string, results []StepResult, removed bool, applyErr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[name]
	if !ok {
		return
	}
	e.Applying = false
	if removed {
		delete(s.entries, name)
		return
	}
	if applyErr != "" {
		e.ApplyErr = applyErr
		e.UpdatedAt = time.Now()
		return
	}
	e.Pending = nil
	e.PendingDelete = false
	e.Results = results
	e.ApplyErr = ""
	e.UpdatedAt = time.Now()
}

// UpdateVerify records a verification's outcome for the entry named.
// It does not move UpdatedAt: a poll that confirms the status is not
// a change to the record.
func (s *Store) UpdateVerify(name string, status Status, diffs []Diff, verifyErr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[name]; ok {
		e.Status = status
		e.Diffs = diffs
		e.VerifyErr = verifyErr
	}
}
