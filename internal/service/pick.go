package service

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// PickRun chooses which run to show and builds the header lines for printed pages.
// runID > 0 = that run; otherwise the APPROVED run if there is one, otherwise the
// newest finished run (marked "not approved").
func PickRun(ctx context.Context, st *store.Store, inst store.Institution, runID int64) (store.Run, []string, error) {
	banner := []string{inst.Name + " Timetable"}
	keys := make([]string, 0, len(inst.Meta))
	for k := range inst.Meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(inst.Meta[k]); v != "" {
			banner = append(banner, k+": "+v)
		}
	}
	appr, aerr := st.GetApproval(ctx, inst.ID)
	hasAppr := aerr == nil

	var run store.Run
	var err error
	switch {
	case runID > 0:
		run, err = st.GetRun(ctx, runID)
		if err == nil && run.InstitutionID != inst.ID {
			err = store.ErrNotFound
		}
	case hasAppr:
		run, err = st.GetRun(ctx, appr.RunID)
	default:
		runs, lerr := st.ListRuns(ctx, inst.ID)
		if lerr != nil {
			return run, banner, lerr
		}
		err = store.ErrNotFound
		for _, r := range runs {
			if r.Status == "done" || r.Status == "partial" {
				run, err = r, nil
				break
			}
		}
	}
	if err != nil {
		return run, banner, err
	}
	if hasAppr && appr.RunID == run.ID {
		line := "Approved"
		if appr.ApprovedBy != "" {
			line += " by " + appr.ApprovedBy
		}
		if appr.EffectiveFrom != "" {
			line += " w.e.f " + appr.EffectiveFrom
		}
		banner = append(banner, line)
	} else {
		banner = append(banner, "Latest — not approved (run "+strconv.FormatInt(run.ID, 10)+", "+run.Status+")")
	}
	return run, banner, nil
}
