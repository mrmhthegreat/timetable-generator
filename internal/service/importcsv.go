package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// ColumnMapper can guess which CSV column is which field (an AI model, for
// example). It is only asked when the built-in matching cannot find the
// required columns, and its answer is checked before it is used.
type ColumnMapper interface {
	MapColumns(ctx context.Context, headers []string, sample [][]string, fields []FieldInfo) (map[string]string, error)
}

// FieldInfo describes a column the importer understands.
type FieldInfo struct {
	Name     string `json:"name"`
	Help     string `json:"help"`
	Required bool   `json:"required"`
}

type fieldSpec struct {
	FieldInfo
	aliases  []string // whole-header matches (after removing spaces/punctuation, lower case)
	keywords []string // partial matches, used only when nothing else matched
}

// Order matters: earlier fields claim headers first ("Teacher Name" must be a
// teacher, not a course name).
var csvFields = []fieldSpec{
	{FieldInfo{"teacher", "who teaches it", true}, []string{"teachername", "teacher", "instructor", "faculty", "facultymember", "lecturer", "teachers"}, []string{"teacher", "instructor", "faculty", "lecturer"}},
	{FieldInfo{"dept", "department (lets you import one department out of a shared file)", false}, []string{"departmentname", "department", "dept"}, []string{"department", "dept"}},
	{FieldInfo{"class", "the class / section / semester the lesson is for", true}, []string{"class", "classname", "group", "section", "program", "classsection", "batch"}, []string{"class", "section", "semester", "group", "batch"}},
	{FieldInfo{"code", "course / subject code", true}, []string{"coursecodes", "coursecode", "code", "subjectcode", "courseid", "subjectid", "coursenumber"}, []string{"code"}},
	{FieldInfo{"theory", "theory credit hours (converted to sessions)", false}, []string{"theorycrhr", "theory", "theorycredit", "theorycredits", "credits", "credithours", "crhr", "crhrs"}, []string{"theory", "credit", "crhr"}},
	{FieldInfo{"lab", "lab credit hours (a lab credit = one 3-hour session)", false}, []string{"labcrhr", "lab", "labcredit", "labcredits", "labhours"}, []string{"lab"}},
	{FieldInfo{"sessions", "sessions per week; use this INSTEAD of credit hours (typical for schools)", false}, []string{"sessions", "sessionsperweek", "periodsperweek", "classesperweek", "lecturesperweek", "weeklyperiods", "perweek"}, []string{"perweek", "sessions", "weekly"}},
	{FieldInfo{"periods", "periods per session (default 1)", false}, []string{"periodspersession", "sessionlength", "duration", "periodsperclass", "length"}, []string{"persession", "duration"}},
	{FieldInfo{"room", "room kind needed: lecture, lab, hall... (default lecture)", false}, []string{"room", "roomtype", "roomkind"}, []string{"roomtype", "roomkind"}},
	{FieldInfo{"strength", "number of students in the class", false}, []string{"strength", "students", "studentstrength", "size", "classsize"}, []string{"strength", "students"}},
	{FieldInfo{"merge", "yes = all rows with the same course code are ONE shared class", false}, []string{"merge", "mergeall", "mergeallinone", "combined", "shared"}, []string{"merge", "combined"}},
	{FieldInfo{"name", "course / subject name", false}, []string{"name", "coursename", "subjectname", "title", "coursetitle", "subject", "course"}, []string{"name", "title", "subject", "course"}},
}

// Fields lists the columns the importer understands (for the API and docs).
func Fields() []FieldInfo {
	out := make([]FieldInfo, len(csvFields))
	for i, f := range csvFields {
		out[i] = f.FieldInfo
	}
	return out
}

func normHeader(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimPrefix(h, "\ufeff")) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// DetectColumns matches headers to fields: explicit mapping first, then exact
// known names, then partial matches. It returns field -> column index.
func DetectColumns(headers []string, explicit map[string]string) map[string]int {
	col := map[string]int{}
	used := map[int]bool{}
	norm := make([]string, len(headers))
	for i, h := range headers {
		norm[i] = normHeader(h)
	}
	for field, header := range explicit {
		for i, n := range norm {
			if !used[i] && (n == normHeader(header) || headers[i] == header) {
				col[field], used[i] = i, true
				break
			}
		}
	}
	for _, f := range csvFields {
		if _, ok := col[f.Name]; ok {
			continue
		}
		for i, n := range norm {
			if used[i] {
				continue
			}
			for _, a := range f.aliases {
				if n == a {
					col[f.Name], used[i] = i, true
					break
				}
			}
			if _, ok := col[f.Name]; ok {
				break
			}
		}
	}
	for _, f := range csvFields {
		if _, ok := col[f.Name]; ok {
			continue
		}
	next:
		for i, n := range norm {
			if used[i] || n == "" {
				continue
			}
			for _, k := range f.keywords {
				if strings.Contains(n, k) {
					col[f.Name], used[i] = i, true
					break next
				}
			}
		}
	}
	return col
}

// missing lists required things that were not found.
func missing(col map[string]int) []string {
	var out []string
	for _, f := range csvFields {
		if f.Required {
			if _, ok := col[f.Name]; !ok {
				out = append(out, f.Name)
			}
		}
	}
	_, th := col["theory"]
	_, lb := col["lab"]
	_, se := col["sessions"]
	if !th && !lb && !se {
		out = append(out, "theory or lab or sessions")
	}
	return out
}

// MissingColumnsError: the file's columns could not be recognised.
type MissingColumnsError struct {
	Missing  []string          `json:"missing"`
	Headers  []string          `json:"headers"`
	Detected map[string]string `json:"detected"`
	Fields   []FieldInfo       `json:"fields"`
}

func (e *MissingColumnsError) Error() string {
	return "could not recognise these columns: " + strings.Join(e.Missing, ", ") + " (tell me which header is which with the map option)"
}

type ImportOptions struct {
	PeriodMinutes    int               // length of one period; converts credit hours to periods. Default 90.
	CreditMinutes    int               // minutes of teaching per theory credit hour per week. Default 60.
	LabCreditMinutes int               // minutes per lab credit hour. Default 180.
	Department       string            // only import rows of this department
	DryRun           bool              // check and count, save nothing
	Mapping          map[string]string // field -> header text, to override detection
	Mapper           ColumnMapper      // optional AI help for unrecognised headers
}

type ImportResult struct {
	Rows            int               `json:"rows"`
	SkippedOtherDep int               `json:"skipped_other_department"`
	LessonsCreated  int               `json:"lessons_created"`
	LessonsExisting int               `json:"lessons_existing"`
	Columns         map[string]string `json:"columns"` // field -> the header it was matched to
	Ignored         []string          `json:"ignored_columns,omitempty"`
	Errors          []string          `json:"errors,omitempty"`
	DryRun          bool              `json:"dry_run"`
}

// ImportError carries row-level problems; nothing was saved.
type ImportError struct{ Result ImportResult }

func (e *ImportError) Error() string {
	return fmt.Sprintf("the file has %d problem(s); nothing was imported", len(e.Result.Errors))
}

// creditPlan converts credit hours to (sessions per week, periods per session).
// Theory: 1 credit = 1 session; 2+ credits = 2 sessions (e.g. 3 credits at 90-minute
// periods = 2 x 90 min; 2 credits = 2 x 60 min). A lab is one long session.
func creditPlan(credits float64, isLab bool, p ImportOptions) (sessions, periods int) {
	sessions = 1
	minutes := credits * float64(p.CreditMinutes)
	if isLab {
		minutes = credits * float64(p.LabCreditMinutes)
	} else if credits >= 2 {
		sessions = 2
		minutes /= 2
	}
	periods = int(math.Ceil(minutes/float64(p.PeriodMinutes) - 1e-9))
	if periods < 1 {
		periods = 1
	}
	return
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "y", "yes", "true", "t", "x":
		return true
	}
	return false
}

func sniffDelimiter(data []byte) rune {
	line := data
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		line = data[:i]
	}
	best, bestN := ',', 0
	for _, d := range []rune{',', ';', '\t', '|'} {
		if n := strings.Count(string(line), string(d)); n > bestN {
			best, bestN = d, n
		}
	}
	return best
}

func readCSV(r io.Reader) ([][]string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if isXLSX(data) { // an Excel workbook is accepted wherever a CSV is
		rows, err := xlsxRows(data)
		if err != nil {
			return nil, err
		}
		if len(rows) < 2 {
			return nil, fmt.Errorf("the spreadsheet needs a header row and at least one data row")
		}
		return rows, nil
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	cr := csv.NewReader(bytes.NewReader(data))
	cr.Comma = sniffDelimiter(data)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	cr.LazyQuotes = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("cannot read the CSV: %w", err)
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("the CSV needs a header row and at least one data row")
	}
	return rows, nil
}

// Suggest reports how the file's columns would be matched (built-in rules
// first, then the optional AI mapper for what is still missing). Nothing is saved.
func Suggest(ctx context.Context, r io.Reader, mapper ColumnMapper) (map[string]string, []string, error) {
	rows, err := readCSV(r)
	if err != nil {
		return nil, nil, err
	}
	col := DetectColumns(rows[0], nil)
	if mapper != nil && len(missing(col)) > 0 {
		if m, err := mapper.MapColumns(ctx, rows[0], sample(rows), Fields()); err == nil {
			col = DetectColumns(rows[0], m)
		}
	}
	out := map[string]string{}
	for f, i := range col {
		out[f] = rows[0][i]
	}
	return out, missing(col), nil
}

func sample(rows [][]string) [][]string {
	if len(rows) > 4 {
		return rows[1:4]
	}
	return rows[1:]
}

type pendingLesson struct {
	groupIDs []int64
	sessions int
	periods  int
	roomKind string
	isLab    bool
}

type lessonKey struct {
	subject, teacher, group int64
	lab, merged             bool
}

// ImportCSV loads a spreadsheet of "who teaches what to which class" into an
// institution in one all-or-nothing step. Importing the same file again does
// not create duplicates.
func ImportCSV(ctx context.Context, st *store.Store, instID int64, r io.Reader, opt ImportOptions) (ImportResult, error) {
	res := ImportResult{DryRun: opt.DryRun, Columns: map[string]string{}}
	if opt.PeriodMinutes <= 0 {
		opt.PeriodMinutes = 90
	}
	if opt.CreditMinutes <= 0 {
		opt.CreditMinutes = 60
	}
	if opt.LabCreditMinutes <= 0 {
		opt.LabCreditMinutes = 180
	}
	if _, err := st.GetInstitution(ctx, instID); err != nil {
		return res, err
	}
	rows, err := readCSV(r)
	if err != nil {
		return res, err
	}
	headers := rows[0]
	col := DetectColumns(headers, opt.Mapping)
	if miss := missing(col); len(miss) > 0 && opt.Mapper != nil {
		if m, err := opt.Mapper.MapColumns(ctx, headers, sample(rows), Fields()); err == nil {
			merged := map[string]string{}
			for f, h := range m {
				merged[f] = h
			}
			for f, h := range opt.Mapping { // the user's own choices always win
				merged[f] = h
			}
			col = DetectColumns(headers, merged)
		}
	}
	for f, i := range col {
		res.Columns[f] = headers[i]
	}
	usedIdx := map[int]bool{}
	for _, i := range col {
		usedIdx[i] = true
	}
	for i, h := range headers {
		if !usedIdx[i] && strings.TrimSpace(h) != "" {
			res.Ignored = append(res.Ignored, h)
		}
	}
	if miss := missing(col); len(miss) > 0 {
		det := map[string]string{}
		for f, h := range res.Columns {
			det[f] = h
		}
		return res, &MissingColumnsError{Missing: miss, Headers: headers, Detected: det, Fields: Fields()}
	}

	get := func(row []string, f string) string {
		if i, ok := col[f]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	num := func(row []string, f string, line int, bad *[]string) float64 {
		v := get(row, f)
		if v == "" {
			return 0
		}
		x, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
		if err != nil || x < 0 {
			*bad = append(*bad, fmt.Sprintf("line %d: %q in column %q is not a number", line, v, res.Columns[f]))
			return 0
		}
		return x
	}

	err = st.InTx(ctx, func(tx *store.Tx) error {
		var order []lessonKey
		pend := map[lessonKey]*pendingLesson{}
		var problems []string

		for n, row := range rows[1:] {
			line := n + 2
			if strings.TrimSpace(strings.Join(row, "")) == "" {
				continue
			}
			if opt.Department != "" && !strings.EqualFold(get(row, "dept"), opt.Department) {
				res.SkippedOtherDep++
				continue
			}
			res.Rows++
			code, class, teacher := strings.ToUpper(get(row, "code")), get(row, "class"), get(row, "teacher")
			if code == "" || class == "" || teacher == "" {
				problems = append(problems, fmt.Sprintf("line %d: course code, class and teacher are all required", line))
				continue
			}
			before := len(problems)
			theory := num(row, "theory", line, &problems)
			lab := num(row, "lab", line, &problems)
			sessions := int(num(row, "sessions", line, &problems))
			periods := int(num(row, "periods", line, &problems))
			strength := int(num(row, "strength", line, &problems))
			if len(problems) > before {
				continue
			}
			if theory == 0 && lab == 0 && sessions == 0 {
				problems = append(problems, fmt.Sprintf("line %d: no theory credit hours, lab credit hours or sessions per week", line))
				continue
			}

			sub, err := tx.UpsertSubject(ctx, instID, code, get(row, "name"))
			if err != nil {
				return err
			}
			level := class
			if f := strings.Fields(class); len(f) > 1 {
				level = f[len(f)-1]
			}
			grp, err := tx.UpsertGroup(ctx, instID, class, level, strength)
			if err != nil {
				return err
			}
			tch, err := tx.UpsertTeacher(ctx, instID, teacher)
			if err != nil {
				return err
			}
			merged := truthy(get(row, "merge"))

			add := func(isLab bool, s, p int, kind string) {
				k := lessonKey{subject: sub.ID, teacher: tch.ID, lab: isLab, merged: merged}
				if !merged {
					k.group = grp.ID
				}
				if pl, ok := pend[k]; ok {
					pl.groupIDs = append(pl.groupIDs, grp.ID)
					return
				}
				pend[k] = &pendingLesson{groupIDs: []int64{grp.ID}, sessions: s, periods: p, roomKind: kind, isLab: isLab}
				order = append(order, k)
			}
			kind := get(row, "room")
			if kind == "" {
				kind = "lecture"
			}
			switch {
			case sessions > 0:
				if periods <= 0 {
					periods = 1
				}
				add(false, sessions, periods, kind)
			case theory > 0:
				s, p := creditPlan(theory, false, opt)
				add(false, s, p, kind)
			}
			if lab > 0 {
				s, p := creditPlan(lab, true, opt)
				add(true, s, p, "lab")
			}
		}
		if len(problems) > 0 {
			res.Errors = problems
			return &ImportError{Result: res}
		}

		for _, k := range order {
			p := pend[k]
			if id, err := tx.FindLesson(ctx, instID, k.subject, k.teacher, p.groupIDs[0], p.isLab); err != nil {
				return err
			} else if id != 0 {
				res.LessonsExisting++
				continue
			}
			if _, err := tx.CreateLesson(ctx, instID, store.LessonInput{
				SubjectID: k.subject, TeacherID: k.teacher, GroupIDs: p.groupIDs, RoomKind: p.roomKind,
				SessionsPerWeek: p.sessions, PeriodsPerSession: p.periods, IsLab: p.isLab,
			}); err != nil {
				return err
			}
			res.LessonsCreated++
		}
		if opt.DryRun {
			return store.ErrRollback
		}
		return nil
	})
	return res, err
}
