package store

import (
	"encoding/json"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
)

type Institution struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	Kind          string            `json:"kind"`           // school, college, university, or anything you like
	WorkingDays   []int             `json:"working_days"`   // ISO weekdays 1=Mon..7=Sun; order = day index
	ActiveProfile string            `json:"active_profile"` // which bell schedule is displayed
	Rules         scheduler.Rules   `json:"rules"`
	Meta          map[string]string `json:"meta"`         // free header lines for printed pages: "Prepared by", "HOD", ...
	PublicPages   bool              `json:"public_pages"` // false = the HTML pages need a login
	Locked        bool              `json:"locked"`       // frozen: nothing can be changed until an owner unfreezes it
	CreatedAt     string            `json:"created_at"`
}

type TimeRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type Period struct {
	Idx     int                  `json:"idx"`
	Label   string               `json:"label"`
	IsBreak bool                 `json:"is_break"`
	Times   map[string]TimeRange `json:"times"` // profile name -> clock times; "default" always present
}

type Room struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Capacity int    `json:"capacity"`
}

type Teacher struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	MaxPerDay  int    `json:"max_per_day"`
	MaxPerWeek int    `json:"max_per_week"`
	// PersonKey links the records of one real person across institutions
	// (an email address or staff number). Records with the same key are never
	// booked at the same clock time in different institutions' approved timetables.
	PersonKey string `json:"person_key"`
}

type Group struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Level    string `json:"level"`
	Strength int    `json:"strength"`
}

type Subject struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type Retake struct {
	GroupID  int64 `json:"group_id"`
	Students int   `json:"students"`
}

type Pin struct {
	ID     int64 `json:"id"`
	Day    int   `json:"day"`
	Start  int   `json:"start"`
	RoomID int64 `json:"room_id,omitempty"`
}

type Lesson struct {
	ID                int64    `json:"id"`
	SubjectID         int64    `json:"subject_id"`
	TeacherID         int64    `json:"teacher_id"`
	RoomKind          string   `json:"room_kind"`
	FixedRoomID       int64    `json:"fixed_room_id,omitempty"`
	SessionsPerWeek   int      `json:"sessions_per_week"`
	PeriodsPerSession int      `json:"periods_per_session"`
	IsLab             bool     `json:"is_lab"`
	GroupIDs          []int64  `json:"group_ids"`
	Retake            []Retake `json:"retake_groups"`
	Pins              []Pin    `json:"pins"`
}

// Unavailable: kind is "teacher", "room" or "group".
type Unavailable struct {
	Kind   string `json:"kind"`
	RefID  int64  `json:"ref_id"`
	Day    int    `json:"day"`
	Period int    `json:"period"`
}

type Run struct {
	ID            int64           `json:"id"`
	InstitutionID int64           `json:"institution_id"`
	Status        string          `json:"status"` // queued, running, done, partial, failed
	Seed          int64           `json:"seed"`
	Placed        int             `json:"placed"`
	Total         int             `json:"total"`
	Params        json.RawMessage `json:"params"`
	Report        json.RawMessage `json:"report"`
	Error         string          `json:"error"`
	CreatedAt     string          `json:"created_at"`
}

type Entry struct {
	ID        int64  `json:"id"`
	RunID     int64  `json:"run_id"`
	LessonID  int64  `json:"lesson_id"`
	Day       int    `json:"day"`
	Start     int    `json:"start"`
	Duration  int    `json:"duration"`
	RoomID    int64  `json:"room_id"`
	TeacherID int64  `json:"teacher_id"`
	Source    string `json:"source"` // solver, manual, ai
}

// EntryView is an Entry with names filled in, for pages and API responses.
type EntryView struct {
	Entry
	SubjectCode string   `json:"subject_code"`
	SubjectName string   `json:"subject_name"`
	TeacherName string   `json:"teacher_name"`
	RoomName    string   `json:"room_name"`
	IsLab       bool     `json:"is_lab"`
	GroupNames  []string `json:"group_names"`
	RetakeNames []string `json:"retake_names"`
}

type EntryFilter struct{ TeacherID, RoomID, GroupID int64 }

type Approval struct {
	InstitutionID int64  `json:"institution_id"`
	RunID         int64  `json:"run_id"`
	ApprovedBy    string `json:"approved_by"`
	EffectiveFrom string `json:"effective_from"`
	ApprovedAt    string `json:"approved_at"`
}
