package service

import (
	"context"
	"io"
	"regexp"
	"strings"

	"github.com/mrmhthegreat/timetable-generator/internal/export"
	"github.com/mrmhthegreat/timetable-generator/internal/grid"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

type ExportRequest struct {
	RunID   int64  // 0 = the approved run, else the newest finished one
	Profile string // bell-schedule profile for the clock times; "" = the institution's active one
	Scope   string // "groups" (default), "teachers" or "rooms"
	ID      int64  // only this class / teacher / room
	Format  string // "pdf" or "xlsx"
}

type ExportInfo struct {
	Filename    string
	ContentType string
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		return "timetable"
	}
	return s
}

// BuildExport collects what a PDF / Excel file needs.
func BuildExport(ctx context.Context, st *store.Store, inst store.Institution, req ExportRequest) (export.Doc, store.Run, error) {
	var doc export.Doc
	run, banner, err := PickRun(ctx, st, inst, req.RunID)
	if err != nil {
		return doc, run, err
	}
	doc.Banner = banner
	periods, err := st.ListPeriods(ctx, inst.ID)
	if err != nil {
		return doc, run, err
	}
	profile := req.Profile
	if profile == "" {
		profile = inst.ActiveProfile
	}
	known := false
	for _, n := range store.ProfileNames(periods) {
		known = known || n == profile
	}
	if !known {
		profile = "default"
	}

	scope := req.Scope
	if scope == "" {
		scope = "groups"
	}
	type target struct {
		title string
		f     store.EntryFilter
	}
	var targets []target
	switch scope {
	case "groups":
		gs, err := st.ListGroups(ctx, inst.ID)
		if err != nil {
			return doc, run, err
		}
		for _, g := range gs {
			if req.ID == 0 || req.ID == g.ID {
				targets = append(targets, target{g.Name, store.EntryFilter{GroupID: g.ID}})
			}
		}
	case "teachers":
		ts, err := st.ListTeachers(ctx, inst.ID)
		if err != nil {
			return doc, run, err
		}
		for _, t := range ts {
			if req.ID == 0 || req.ID == t.ID {
				targets = append(targets, target{t.Name, store.EntryFilter{TeacherID: t.ID}})
			}
		}
	case "rooms":
		rs, err := st.ListRooms(ctx, inst.ID)
		if err != nil {
			return doc, run, err
		}
		for _, r := range rs {
			if req.ID == 0 || req.ID == r.ID {
				targets = append(targets, target{"Room " + r.Name, store.EntryFilter{RoomID: r.ID}})
			}
		}
	default:
		return doc, run, store.InvalidError{Msg: `scope must be "groups", "teachers" or "rooms"`}
	}
	if len(targets) == 0 {
		return doc, run, store.ErrNotFound
	}
	for _, t := range targets {
		es, err := st.ListEntries(ctx, run.ID, t.f)
		if err != nil {
			return doc, run, err
		}
		doc.Grids = append(doc.Grids, grid.Build(t.title, profile, inst, periods, es, false))
	}

	all, err := st.ListEntries(ctx, run.ID, store.EntryFilter{})
	if err != nil {
		return doc, run, err
	}
	days := grid.DayNames(inst)
	for _, e := range all {
		from, to := grid.TimeRange(profile, periods, e.Start, e.Duration)
		day := ""
		if e.Day < len(days) {
			day = days[e.Day]
		}
		doc.Sessions = append(doc.Sessions, export.Session{
			Day: day, From: from, To: to, Periods: e.Duration, Code: e.SubjectCode, Subject: e.SubjectName,
			Teacher: e.TeacherName, Room: e.RoomName, Classes: strings.Join(e.GroupNames, ", "),
			Retake: strings.Join(e.RetakeNames, ", "), Lab: e.IsLab, Source: e.Source,
		})
	}
	return doc, run, nil
}

// Export writes the file to w and says what to call it.
func Export(ctx context.Context, st *store.Store, instID int64, req ExportRequest, w io.Writer) (ExportInfo, error) {
	format := strings.ToLower(req.Format)
	if format != "pdf" && format != "xlsx" {
		return ExportInfo{}, store.InvalidError{Msg: `format must be "pdf" or "xlsx"`}
	}
	inst, err := st.GetInstitution(ctx, instID)
	if err != nil {
		return ExportInfo{}, err
	}
	doc, _, err := BuildExport(ctx, st, inst, req)
	if err != nil {
		return ExportInfo{}, err
	}
	scope := req.Scope
	if scope == "" {
		scope = "groups"
	}
	info := ExportInfo{Filename: slug(inst.Name) + "-" + scope + "." + format}
	if format == "pdf" {
		info.ContentType = "application/pdf"
		return info, export.PDF(w, doc)
	}
	info.ContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	return info, export.XLSX(w, doc)
}
