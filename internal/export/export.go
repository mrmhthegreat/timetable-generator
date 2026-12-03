// Package export writes timetables as PDF and Excel files.
package export

import (
	"strings"

	"github.com/mrmhthegreat/timetable-generator/internal/grid"
)

// Doc is everything an export needs. It knows nothing about the database.
type Doc struct {
	Banner   []string    // header lines: institution, HOD, "Approved by ..."
	Grids    []grid.Grid // one page / sheet each
	Sessions []Session   // the flat list (Excel "All sessions" sheet)
}

// Session is one row of the flat list.
type Session struct {
	Day, From, To          string
	Periods                int
	Code, Subject, Teacher string
	Room, Classes, Retake  string
	Lab                    bool
	Source                 string
}

func join(xs []string) string { return strings.Join(xs, ", ") }

// lines is the text shown inside one timetable cell, most important first.
func lines(c grid.Cell) []string {
	e := c.E
	out := []string{e.SubjectCode}
	if e.SubjectName != "" && e.SubjectName != e.SubjectCode {
		out = append(out, e.SubjectName)
	}
	out = append(out, e.TeacherName, "Room "+e.RoomName)
	if len(e.GroupNames) > 0 {
		out = append(out, join(e.GroupNames))
	}
	if len(e.RetakeNames) > 0 {
		out = append(out, "retake: "+join(e.RetakeNames))
	}
	return out
}
