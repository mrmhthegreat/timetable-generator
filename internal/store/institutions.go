package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

func parseDays(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n >= 1 && n <= 7 {
			out = append(out, n)
		}
	}
	return out
}

func joinDays(d []int) string {
	s := make([]string, len(d))
	for i, n := range d {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

// HashKey is how tenant API keys are stored (never in clear text).
func HashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

func (in *Institution) normalize() error {
	if strings.TrimSpace(in.Name) == "" {
		return invalid("name is required")
	}
	if strings.TrimSpace(in.Kind) == "" {
		in.Kind = "custom"
	}
	if len(in.WorkingDays) == 0 {
		in.WorkingDays = []int{1, 2, 3, 4, 5}
	}
	seen := map[int]bool{}
	for _, d := range in.WorkingDays {
		if d < 1 || d > 7 || seen[d] {
			return invalid("working_days must be distinct numbers from 1 (Mon) to 7 (Sun)")
		}
		seen[d] = true
	}
	if in.ActiveProfile == "" {
		in.ActiveProfile = "default"
	}
	if in.Meta == nil {
		in.Meta = map[string]string{}
	}
	r := in.Rules
	for _, v := range []int{r.LabGap, r.MaxGroupPerDay, r.MaxGroupConsecutive, r.MaxTeacherConsecutive, r.MaxLessonPerDay} {
		if v < 0 {
			return invalid("rules cannot be negative")
		}
	}
	return nil
}

// CreateInstitution adds a tenant. keyHash may be "" (no tenant key).
func (s *Store) CreateInstitution(ctx context.Context, in Institution, keyHash string) (Institution, error) {
	if err := in.normalize(); err != nil {
		return in, err
	}
	rules, _ := json.Marshal(in.Rules)
	meta, _ := json.Marshal(in.Meta)
	in.CreatedAt = now()
	in.PublicPages = true
	id, err := s.c().insertID(ctx, `INSERT INTO institutions (name, kind, working_days, active_profile, rules, meta, api_key_hash, created_at, public_pages)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, in.Name, in.Kind, joinDays(in.WorkingDays), in.ActiveProfile, string(rules), string(meta), keyHash, in.CreatedAt, true)
	in.ID = id
	return in, err
}

const instCols = `id, name, kind, working_days, active_profile, rules, meta, created_at, public_pages, locked`

type scanner interface{ Scan(dest ...any) error }

func scanInstitution(r scanner) (Institution, error) {
	var in Institution
	var days, rules, meta string
	if err := r.Scan(&in.ID, &in.Name, &in.Kind, &days, &in.ActiveProfile, &rules, &meta, &in.CreatedAt, &in.PublicPages, &in.Locked); err != nil {
		return in, mapErr(err)
	}
	in.WorkingDays = parseDays(days)
	_ = json.Unmarshal([]byte(rules), &in.Rules)
	_ = json.Unmarshal([]byte(meta), &in.Meta)
	if in.Meta == nil {
		in.Meta = map[string]string{}
	}
	return in, nil
}

func (s *Store) GetInstitution(ctx context.Context, id int64) (Institution, error) {
	return scanInstitution(s.c().row(ctx, `SELECT `+instCols+` FROM institutions WHERE id = ?`, id))
}

func (s *Store) ListInstitutions(ctx context.Context) ([]Institution, error) {
	rows, err := s.c().query(ctx, `SELECT `+instCols+` FROM institutions ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Institution{}
	for rows.Next() {
		in, err := scanInstitution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) UpdateInstitution(ctx context.Context, in Institution) error {
	if err := in.normalize(); err != nil {
		return err
	}
	rules, _ := json.Marshal(in.Rules)
	meta, _ := json.Marshal(in.Meta)
	res, err := s.c().exec(ctx, `UPDATE institutions SET name=?, kind=?, working_days=?, active_profile=?, rules=?, meta=?, public_pages=? WHERE id=?`,
		in.Name, in.Kind, joinDays(in.WorkingDays), in.ActiveProfile, string(rules), string(meta), in.PublicPages, in.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetKeyHash(ctx context.Context, id int64, hash string) error {
	res, err := s.c().exec(ctx, `UPDATE institutions SET api_key_hash=? WHERE id=?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// InstitutionByKeyHash finds the tenant a key belongs to.
func (s *Store) InstitutionByKeyHash(ctx context.Context, hash string) (int64, error) {
	if hash == "" {
		return 0, ErrNotFound
	}
	var id int64
	err := s.c().row(ctx, `SELECT id FROM institutions WHERE api_key_hash = ?`, hash).Scan(&id)
	return id, mapErr(err)
}

// ---- periods & bell-schedule profiles -----------------------------------

// SetPeriods replaces the bell schedule. Each period needs a "default" time
// range; any other profile names (ramadan, summer...) are optional extras.
func (s *Store) SetPeriods(ctx context.Context, instID int64, ps []Period) error {
	if len(ps) == 0 {
		return invalid("at least one period is required")
	}
	for i, p := range ps {
		if _, ok := p.Times["default"]; !ok {
			return invalid("period %d needs times for the \"default\" profile", i+1)
		}
	}
	return s.tx(ctx, func(c conn) error {
		if _, err := c.exec(ctx, `DELETE FROM period_times WHERE institution_id=?`, instID); err != nil {
			return err
		}
		if _, err := c.exec(ctx, `DELETE FROM periods WHERE institution_id=?`, instID); err != nil {
			return err
		}
		for i, p := range ps {
			if _, err := c.exec(ctx, `INSERT INTO periods (institution_id, idx, label, is_break) VALUES (?,?,?,?)`, instID, i, p.Label, p.IsBreak); err != nil {
				return err
			}
			for prof, tr := range p.Times {
				if _, err := c.exec(ctx, `INSERT INTO period_times (institution_id, idx, profile, start_time, end_time) VALUES (?,?,?,?,?)`,
					instID, i, prof, tr.Start, tr.End); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Store) ListPeriods(ctx context.Context, instID int64) ([]Period, error) {
	rows, err := s.c().query(ctx, `SELECT idx, label, is_break FROM periods WHERE institution_id=? ORDER BY idx`, instID)
	if err != nil {
		return nil, err
	}
	out := []Period{}
	for rows.Next() {
		p := Period{Times: map[string]TimeRange{}}
		if err := rows.Scan(&p.Idx, &p.Label, &p.IsBreak); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	trs, err := s.c().query(ctx, `SELECT idx, profile, start_time, end_time FROM period_times WHERE institution_id=?`, instID)
	if err != nil {
		return nil, err
	}
	defer trs.Close()
	for trs.Next() {
		var idx int
		var prof string
		var tr TimeRange
		if err := trs.Scan(&idx, &prof, &tr.Start, &tr.End); err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].Idx == idx {
				out[i].Times[prof] = tr
			}
		}
	}
	return out, trs.Err()
}

// ProfileNames lists the bell-schedule profiles defined for an institution.
func ProfileNames(ps []Period) []string {
	set := map[string]bool{}
	for _, p := range ps {
		for k := range p.Times {
			set[k] = true
		}
	}
	var out []string
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
