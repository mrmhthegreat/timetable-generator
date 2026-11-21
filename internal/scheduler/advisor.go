package scheduler

import (
	"context"
	"encoding/json"
)

// Hints let an outside helper (an AI model, a rules file, a human) steer the
// solver WITHOUT being able to break it: the solver still enforces every hard
// rule. Hints only change the order and preference of what it tries.
type Hints struct {
	// Lesson ID -> extra priority. Higher = placed earlier (gets best slots).
	Priority map[int64]float64
	// Lesson ID -> slots that would be nice to use.
	Preferred map[int64][]Slot
}

// Advisor is the extension point for AI. Today only NoopAdvisor exists.
// Later you can add e.g. an LLM-backed advisor that:
//   - Hints:   reads the Problem and suggests priorities/preferred slots
//   - Explain: reads a partial Solution and explains / proposes fixes
//
// Anything an Advisor proposes as a concrete change should be checked with
// scheduler.Check before it is saved (and saved with source = 'ai').
type Advisor interface {
	Hints(ctx context.Context, p Problem) (Hints, error)
	Explain(ctx context.Context, p Problem, s Solution) (json.RawMessage, error)
}

// NoopAdvisor does nothing. It is the default.
type NoopAdvisor struct{}

func (NoopAdvisor) Hints(context.Context, Problem) (Hints, error) { return Hints{}, nil }
func (NoopAdvisor) Explain(context.Context, Problem, Solution) (json.RawMessage, error) {
	return nil, nil
}
