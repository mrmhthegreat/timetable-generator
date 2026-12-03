// Package service holds the application logic between the HTTP layer, the
// database and the scheduling engine.
package service

import (
	"context"
	"fmt"
	"sort"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// Preset is a starting point for a kind of institution. Everything in it can
// be changed afterwards: it only saves typing.
type Preset struct {
	Kind          string          `json:"kind"`
	Description   string          `json:"description"`
	WorkingDays   []int           `json:"working_days"`
	Periods       []store.Period  `json:"periods"`
	Rules         scheduler.Rules `json:"rules"`
	PeriodMinutes int             `json:"period_minutes"` // typical period length, used by CSV import to convert credit hours
}

func clock(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// bells builds a day: `count` teaching periods of `length` minutes, with one
// break of `breakLen` minutes after period number `breakAfter` (0 = no break).
func bells(startH, startM, length, count, breakAfter, breakLen int) []store.Period {
	t := startH*60 + startM
	var out []store.Period
	n := 0
	for i := 1; i <= count; i++ {
		out = append(out, store.Period{Label: fmt.Sprint(i), Times: map[string]store.TimeRange{"default": {Start: clock(t), End: clock(t + length)}}})
		t += length
		n++
		if i == breakAfter && breakLen > 0 {
			out = append(out, store.Period{Label: "Break", IsBreak: true, Times: map[string]store.TimeRange{"default": {Start: clock(t), End: clock(t + breakLen)}}})
			t += breakLen
		}
	}
	return out
}

func presets() map[string]Preset {
	uni := []store.Period{ // the 90-minute slots of the original university project
		{Label: "1", Times: map[string]store.TimeRange{"default": {Start: "08:30", End: "10:00"}}},
		{Label: "2", Times: map[string]store.TimeRange{"default": {Start: "10:00", End: "11:30"}}},
		{Label: "3", Times: map[string]store.TimeRange{"default": {Start: "11:30", End: "13:00"}}},
		{Label: "4", Times: map[string]store.TimeRange{"default": {Start: "13:00", End: "14:30"}}},
		{Label: "5", Times: map[string]store.TimeRange{"default": {Start: "14:30", End: "16:30"}}},
	}
	return map[string]Preset{
		"school": {
			Kind: "school", Description: "8 periods of 40 min with a 20 min break; a subject may appear twice a day at most",
			WorkingDays: []int{1, 2, 3, 4, 5}, Periods: bells(8, 0, 40, 8, 4, 20), PeriodMinutes: 40,
			Rules: scheduler.Rules{MaxLessonPerDay: 2, MaxTeacherConsecutive: 4, MaxGroupConsecutive: 4, SpreadWeight: 15},
		},
		"college": {
			Kind: "college", Description: "7 periods of 50 min with a 30 min break; labs need a gap between them",
			WorkingDays: []int{1, 2, 3, 4, 5}, Periods: bells(8, 30, 50, 7, 3, 30), PeriodMinutes: 50,
			Rules: scheduler.Rules{LabGap: 1, MaxLessonPerDay: 2, MaxTeacherConsecutive: 4, MaxGroupConsecutive: 4},
		},
		"university": {
			Kind: "university", Description: "five 90-minute slots (like the original project); labs need a gap; a course once a day",
			WorkingDays: []int{1, 2, 3, 4, 5}, Periods: uni, PeriodMinutes: 90,
			Rules: scheduler.Rules{LabGap: 1, MaxLessonPerDay: 1, MaxTeacherConsecutive: 3, MaxGroupConsecutive: 4},
		},
		"custom": {
			Kind: "custom", Description: "6 periods of 45 min, no special rules: set up your own",
			WorkingDays: []int{1, 2, 3, 4, 5}, Periods: bells(8, 0, 45, 6, 0, 0), PeriodMinutes: 45,
		},
	}
}

// PresetFor returns a copy of the preset for a kind.
func PresetFor(kind string) (Preset, bool) {
	p, ok := presets()[kind]
	return p, ok
}

// PresetList lists all presets, sorted by name.
func PresetList() []Preset {
	m := presets()
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]Preset, 0, len(names))
	for _, k := range names {
		out = append(out, m[k])
	}
	return out
}

// InstitutionSpec is what a caller sends to create an institution.
type InstitutionSpec struct {
	Name        string
	Kind        string // school, college, university, custom, or any label
	Preset      string // which preset to start from; default = Kind if it is a known preset
	WorkingDays []int
	Rules       *scheduler.Rules
	Meta        map[string]string
	Periods     []store.Period
}

// CreateInstitution creates a tenant, starting from a preset where one applies.
// Anything given explicitly overrides the preset.
func CreateInstitution(ctx context.Context, st *store.Store, spec InstitutionSpec, keyHash string) (store.Institution, error) {
	name := spec.Preset
	if name == "" {
		name = spec.Kind
	}
	pre, hasPreset := PresetFor(name)
	if spec.Preset != "" && !hasPreset {
		return store.Institution{}, fmt.Errorf("%w: unknown preset %q (try school, college, university or custom)", store.InvalidError{Msg: "unknown preset"}, spec.Preset)
	}
	in := store.Institution{Name: spec.Name, Kind: spec.Kind, WorkingDays: spec.WorkingDays, Meta: spec.Meta}
	periods := spec.Periods
	if hasPreset {
		if in.Kind == "" {
			in.Kind = pre.Kind
		}
		if len(in.WorkingDays) == 0 {
			in.WorkingDays = pre.WorkingDays
		}
		in.Rules = pre.Rules
		if len(periods) == 0 {
			periods = pre.Periods
		}
	}
	if spec.Rules != nil {
		in.Rules = *spec.Rules
	}
	out, err := st.CreateInstitution(ctx, in, keyHash)
	if err != nil {
		return out, err
	}
	if len(periods) > 0 {
		if err := st.SetPeriods(ctx, out.ID, periods); err != nil {
			return out, err
		}
	}
	return out, nil
}
