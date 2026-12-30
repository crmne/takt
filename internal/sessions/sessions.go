// Package sessions joins scratch markers with live process protection data.
package sessions

import (
	"time"

	"takt.now/takt/internal/protect"
	"takt.now/takt/internal/scratch"
)

type Session struct {
	ID          string     `json:"id"`
	Agent       string     `json:"agent"`
	Account     string     `json:"account,omitempty"`
	PID         int        `json:"pid"`
	Cwd         string     `json:"cwd"`
	Scratch     string     `json:"scratch"`
	Since       time.Time  `json:"since"`
	Active      bool       `json:"active"`
	Protected   bool       `json:"protected"`
	Keep        bool       `json:"keep,omitempty"`
	Expires     *time.Time `json:"expires,omitempty"`
	Clears      *time.Time `json:"clears,omitempty"`
	MemoryBytes uint64     `json:"memory_bytes,omitempty"`
}

func List(root string) ([]Session, error) {
	entries, err := scratch.List(root)
	if err != nil {
		return nil, err
	}
	rows := make([]Session, 0, len(entries))
	for _, e := range entries {
		s := Session{ID: e.ID, Agent: e.Agent, Account: e.Account, Cwd: e.Cwd, PID: e.PID, Scratch: e.Dir, Since: e.Since, Active: e.Active, Keep: e.Keep}
		if !e.Expires.IsZero() {
			s.Expires, s.Clears = &e.Expires, &e.Clears
		}
		if e.Active {
			s.Protected = protect.SessionProtected(e.PID)
			if s.Protected {
				s.MemoryBytes = protect.SessionMemory(e.PID)
			}
		}
		rows = append(rows, s)
	}
	return rows, nil
}
