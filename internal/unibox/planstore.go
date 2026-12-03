package unibox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A plan an agent puts to the person waits in a file of the host's, where
// no sandbox reaches: the dialog over the asking session decides it, or
// unibox plan from any terminal, and the asking session reads what became
// of it there.

// StoredPlan is a plan waiting for the person, or decided.
type StoredPlan struct {
	Plan
	// From is the task that asked, and Sandbox its sandbox.
	From    string `json:"from"`
	Sandbox string `json:"sandbox"`
	// Terminal is the asking session's, which here is split from.
	Terminal string    `json:"terminal,omitempty"`
	Created  time.Time `json:"created"`
}

// planKeep is how long a decided plan is kept for its asker to read.
const planKeep = 24 * time.Hour

func (p Paths) plansDir() string { return filepath.Join(p.Config, "plans") }

func (p Paths) planFile(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return "", fmt.Errorf("there is no plan %q", id)
	}
	return filepath.Join(p.plansDir(), id+".json"), nil
}

// SavePlan keeps a plan, readable by the person alone.
func (p Paths) SavePlan(sp StoredPlan) error {
	name, err := p.planFile(sp.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.plansDir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(sp, "", "  ")
	if err != nil {
		return err
	}
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// LoadPlan reads a plan by its id.
func (p Paths) LoadPlan(id string) (StoredPlan, error) {
	var sp StoredPlan
	name, err := p.planFile(id)
	if err != nil {
		return sp, err
	}
	b, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return sp, Fail(4, "plan_not_found", "there is no plan %s; unibox plan lists those waiting", id)
	}
	if err != nil {
		return sp, err
	}
	return sp, json.Unmarshal(b, &sp)
}

// PendingPlans are the plans waiting for the person, the oldest first;
// decided ones past planKeep are removed on the way.
func (p Paths) PendingPlans() ([]StoredPlan, error) {
	entries, err := os.ReadDir(p.plansDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := []StoredPlan{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		sp, err := p.LoadPlan(id)
		if err != nil {
			continue
		}
		if sp.Status != "pending" {
			if time.Since(sp.Created) > planKeep {
				_ = os.Remove(filepath.Join(p.plansDir(), e.Name()))
			}
			continue
		}
		out = append(out, sp)
	}
	slices.SortFunc(out, func(a, b StoredPlan) int { return a.Created.Compare(b.Created) })
	return out, nil
}

// DecidePlan settles a waiting plan, once: a second decision of it, from
// another terminal, is refused.
func (p Paths) DecidePlan(id, status string, results []string) error {
	lock, err := LockFile(filepath.Join(p.plansDir(), "decide.lock"), false, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	sp, err := p.LoadPlan(id)
	if err != nil {
		return err
	}
	if sp.Status != "pending" {
		return fmt.Errorf("plan %s is %s already", id, sp.Status)
	}
	sp.Status, sp.Results = status, results
	return p.SavePlan(sp)
}
