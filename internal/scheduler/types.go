// Package scheduler is the timetable engine. It knows nothing about HTTP or
// databases: it takes a Problem and returns a Solution. That keeps it easy to
// test, and easy to extend (including with AI, see advisor.go).
package scheduler

import "time"

// Slot is one cell of the week grid. Both values are 0-based positions.
type Slot struct {
	Day    int `json:"day"`
	Period int `json:"period"`
}

type Period struct {
	Break bool // never teachable; a session cannot span it
}

type Room struct {
	ID          int64
	Name        string
	Kind        string // "lecture", "lab", "hall"... lessons ask for a kind
	Capacity    int    // 0 = unlimited
	Unavailable []Slot
}

type Teacher struct {
	ID          int64
	Name        string
	MaxPerDay   int // periods, 0 = no limit
	MaxPerWeek  int // periods, 0 = no limit
	Unavailable []Slot
}

type Group struct {
	ID          int64
	Name        string
	Strength    int
	Unavailable []Slot // e.g. a part-time class that only studies afternoons
}

// Pin fixes one session of a lesson at an exact place (a human decision).
type Pin struct {
	Day    int
	Start  int
	RoomID int64 // 0 = let the solver pick a room
}

// Lesson = "this teacher teaches these groups, Sessions times a week, each
// Duration periods long, in a room of RoomKind". Several groups = merged class.
type Lesson struct {
	ID        int64
	Label     string // for messages, e.g. "CSC112 / BSCS 1"
	TeacherID int64
	GroupIDs  []int64
	RoomKind  string
	// FixedRoomID, if set, is the only room this lesson may use.
	FixedRoomID int64
	Sessions    int
	Duration    int
	IsLab       bool // subject to Rules.LabGap
	Pins        []Pin

	// Retake: students of OTHER groups who also attend. Those groups must be
	// free at the same time. RetakeStudents adds to the room capacity needed.
	RetakeGroupIDs []int64
	RetakeStudents int
}

// Rules are the institution's own policies. Every field is optional:
// zero means "no limit" (or the default weight). A school and a university
// simply configure different values.
type Rules struct {
	LabGap                int `json:"lab_gap"`                 // free periods between two lab sessions of one group on a day
	MaxGroupPerDay        int `json:"max_group_per_day"`       // periods a group may study per day
	MaxGroupConsecutive   int `json:"max_group_consecutive"`   // back-to-back periods for a group
	MaxTeacherConsecutive int `json:"max_teacher_consecutive"` // back-to-back periods for a teacher
	MaxLessonPerDay       int `json:"max_lesson_per_day"`      // sessions of one lesson on one day (1 = never twice a day)

	// Soft preferences (weights). 0 = default. Higher = cares more.
	SpreadWeight  float64 `json:"spread_weight"`  // keep a lesson's sessions on different days
	GapWeight     float64 `json:"gap_weight"`     // avoid free gaps inside a group's day
	BalanceWeight float64 `json:"balance_weight"` // spread load evenly over the week
}

func (r Rules) withDefaults() Rules {
	if r.SpreadWeight == 0 {
		r.SpreadWeight = 10
	}
	if r.GapWeight == 0 {
		r.GapWeight = 2
	}
	if r.BalanceWeight == 0 {
		r.BalanceWeight = 0.3
	}
	return r
}

type Problem struct {
	Days     int
	Periods  []Period
	Rooms    []Room
	Teachers []Teacher
	Groups   []Group
	Lessons  []Lesson
	Rules    Rules
}

type Placement struct {
	LessonID  int64 `json:"lesson_id"`
	Day       int   `json:"day"`
	Start     int   `json:"start"`
	Duration  int   `json:"duration"`
	RoomID    int64 `json:"room_id"`
	TeacherID int64 `json:"teacher_id"`
}

type Unplaced struct {
	LessonID int64  `json:"lesson_id"`
	Label    string `json:"label,omitempty"`
	Session  int    `json:"session"`
	Reason   string `json:"reason"`
}

type Solution struct {
	Placements []Placement `json:"placements"`
	Unplaced   []Unplaced  `json:"unplaced"`
	Complete   bool        `json:"complete"`
	Total      int         `json:"total"` // sessions that needed a slot
	Seed       int64       `json:"seed"`
	Nodes      int64       `json:"nodes"`    // search steps + repair moves, for curiosity
	Attempts   int         `json:"attempts"` // restarts used
}

type Options struct {
	Timeout    time.Duration // default 20s
	Workers    int           // parallel searchers, default = CPU count (1 = reproducible)
	Seed       int64         // 0 = random
	NodeBudget int           // DFS steps per attempt, default 3000
	MaxBranch  int           // candidates tried per DFS step, default 8
	RepairIter int           // repair moves per attempt, default scales with problem size
}
