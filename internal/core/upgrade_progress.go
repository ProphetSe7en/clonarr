package core

// upgrade_progress.go: how far a plan read has come, for the page to show
// while it waits.

import "sync"

// UpgradeProgress is how far a plan read has come. It is safe to use from
// several goroutines, and a nil one does nothing.
type UpgradeProgress struct {
	mu   sync.Mutex
	view UpgradeProgressView
}

// UpgradeProgressView is one look at an UpgradeProgress. Total 0 means the
// count is not known ahead.
type UpgradeProgressView struct {
	Step  string `json:"step"`
	Done  int    `json:"done,omitempty"`
	Total int    `json:"total,omitempty"`
	Unit  string `json:"unit,omitempty"`
}

// Step starts a step that has nothing to count.
func (p *UpgradeProgress) Step(step string) {
	p.Count(step, "", 0)
}

// Count starts a step that counts unit, total of them (0: not known).
func (p *UpgradeProgress) Count(step, unit string, total int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.view = UpgradeProgressView{Step: step, Unit: unit, Total: total}
	p.mu.Unlock()
}

// Add counts n more of the current step.
func (p *UpgradeProgress) Add(n int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.view.Done += n
	p.mu.Unlock()
}

// View returns where the read is now.
func (p *UpgradeProgress) View() UpgradeProgressView {
	if p == nil {
		return UpgradeProgressView{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view
}
