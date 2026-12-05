package service

import (
	"context"
	"errors"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// UndoEdit puts a run back as it was before its most recent hand edit.
func (g *Generator) UndoEdit(ctx context.Context, runID, actorID int64, actor string) (store.Run, error) {
	editMu.Lock()
	defer editMu.Unlock()
	run, err := g.editable(ctx, runID)
	if err != nil {
		return run, err
	}
	if err := g.Store.UndoLast(ctx, runID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return run, store.InvalidError{Msg: "there is nothing to undo on this run"}
		}
		return run, err
	}
	_ = g.Store.Audit(ctx, run.InstitutionID, actorID, actor, "timetable.undo", "run "+itoa64(runID))
	return g.Store.GetRun(ctx, runID)
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}
