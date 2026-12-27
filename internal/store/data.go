package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/lancewilhelm/motogp-timing/internal/analysis"
)

var ErrNotFound = errors.New("not found")

type Event struct {
	ID            string
	Year          int
	Code          string
	Name          string
	SponsoredName string
	Circuit       string
	Place         string
	Country       string
	DateStart     string
	DateEnd       string
}

type Session struct {
	ID          string
	EventID     string
	Class       string
	Key         string
	Type        string
	Number      *int
	Date        string
	Status      string
	Condition   map[string]string
	AnalysisURL string
	HasAnalysis bool
	Mismatches  []string
}

type Result struct {
	RiderNumber int
	RiderName   string
	Country     string
	Team        string
	Constructor string
	Position    *int
	Status      string
	TotalLaps   *int
	Time        string
	GapFirst    string
	Points      float64
	BestLap     string
}

func (s *Store) UpsertEvent(ctx context.Context, e Event) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO events
		(id, year, code, name, sponsored_name, circuit, place, country, date_start, date_end, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET year=excluded.year, code=excluded.code, name=excluded.name,
			sponsored_name=excluded.sponsored_name, circuit=excluded.circuit, place=excluded.place,
			country=excluded.country, date_start=excluded.date_start, date_end=excluded.date_end,
			updated_at=excluded.updated_at`,
		e.ID, e.Year, e.Code, e.Name, e.SponsoredName, e.Circuit, e.Place, e.Country, e.DateStart, e.DateEnd, now())
	return err
}

// SessionState reports what is stored for a session.
type SessionState struct {
	Synced        bool
	HasAnalysis   bool
	ParserVersion int
}

func (s *Store) SessionState(ctx context.Context, id string) (SessionState, error) {
	var st SessionState
	var synced sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT synced_at, has_analysis, parser_version FROM sessions WHERE id=?`, id).
		Scan(&synced, &st.HasAnalysis, &st.ParserVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	st.Synced = synced.Valid
	return st, err
}

// SaveSession replaces everything stored for one session.
func (s *Store) SaveSession(ctx context.Context, m Session, results []Result, laps []analysis.Lap) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions
		(id, event_id, class, key, type, number, date, status, condition_json, analysis_url, has_analysis, mismatches_json, parser_version, synced_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET event_id=excluded.event_id, class=excluded.class, key=excluded.key,
			type=excluded.type, number=excluded.number, date=excluded.date, status=excluded.status,
			condition_json=excluded.condition_json, analysis_url=excluded.analysis_url,
			has_analysis=excluded.has_analysis, mismatches_json=excluded.mismatches_json,
			parser_version=excluded.parser_version, synced_at=excluded.synced_at`,
		m.ID, m.EventID, m.Class, m.Key, m.Type, m.Number, m.Date, m.Status, toJSON(m.Condition),
		m.AnalysisURL, m.HasAnalysis, toJSON(m.Mismatches), ParserVersion, now()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM results WHERE session_id=?`, m.ID); err != nil {
		return err
	}
	for _, r := range results {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO results
			(session_id, rider_number, rider_name, country, team, constructor, position, status, total_laps, time, gap_first, points, best_lap)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			m.ID, r.RiderNumber, r.RiderName, r.Country, r.Team, r.Constructor, r.Position, r.Status,
			r.TotalLaps, nullable(r.Time), nullable(r.GapFirst), r.Points, nullable(r.BestLap)); err != nil {
			return err
		}
	}
	if err := insertLaps(ctx, tx, m.ID, laps); err != nil {
		return err
	}
	return tx.Commit()
}

func insertLaps(ctx context.Context, tx *sql.Tx, sessionID string, laps []analysis.Lap) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM laps WHERE session_id=?`, sessionID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO laps
		(session_id, seq, rider_number, lap, run, time_ms, t1_ms, t2_ms, t3_ms, t4_ms, top_speed, cancelled, pit, front_tyre, rear_tyre)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, l := range laps {
		if _, err := stmt.ExecContext(ctx, sessionID, i, l.RiderNumber, l.Lap, l.Run, l.TimeMs,
			l.SectorMs[0], l.SectorMs[1], l.SectorMs[2], l.SectorMs[3], l.TopSpeed,
			l.Cancelled, l.Pit, nullable(l.FrontTyre), nullable(l.RearTyre)); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceLaps stores freshly parsed laps for a session (used when reparsing).
func (s *Store) ReplaceLaps(ctx context.Context, sessionID string, laps []analysis.Lap, mismatches []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertLaps(ctx, tx, sessionID, laps); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET mismatches_json=?, parser_version=? WHERE id=?`,
		toJSON(mismatches), ParserVersion, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Results(ctx context.Context, sessionID string) ([]Result, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT rider_number, rider_name, COALESCE(country,''), COALESCE(team,''),
		COALESCE(constructor,''), position, COALESCE(status,''), total_laps, COALESCE(time,''), COALESCE(gap_first,''),
		COALESCE(points,0), COALESCE(best_lap,'')
		FROM results WHERE session_id=? ORDER BY position IS NULL, position, rider_number`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Result
	for rows.Next() {
		var r Result
		if err := rows.Scan(&r.RiderNumber, &r.RiderName, &r.Country, &r.Team, &r.Constructor, &r.Position,
			&r.Status, &r.TotalLaps, &r.Time, &r.GapFirst, &r.Points, &r.BestLap); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SessionRef identifies a stored session and where its raw files live.
type SessionRef struct {
	ID    string
	Year  int
	Code  string
	Class string
	Key   string
}

// StaleSessions lists sessions parsed by an older parser version.
func (s *Store) StaleSessions(ctx context.Context) ([]SessionRef, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT s.id, e.year, e.code, s.class, s.key FROM sessions s
		JOIN events e ON e.id = s.event_id
		WHERE s.has_analysis = 1 AND s.parser_version < ?`, ParserVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionRef
	for rows.Next() {
		var r SessionRef
		if err := rows.Scan(&r.ID, &r.Year, &r.Code, &r.Class, &r.Key); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LibraryEntry is one synced event in one class.
type LibraryEntry struct {
	Year       int      `json:"year"`
	Code       string   `json:"code"`
	Name       string   `json:"name"`
	Class      string   `json:"class"`
	Date       string   `json:"date"`
	Circuit    string   `json:"circuit"`
	Sessions   []string `json:"sessions"`
	Laps       int      `json:"laps"`
	Mismatches int      `json:"mismatches"`
}

func (s *Store) Library(ctx context.Context) ([]LibraryEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.year, e.code, e.name, s.class, COALESCE(e.date_start,''), COALESCE(e.circuit,''),
		s.key, COALESCE(s.date,''), COALESCE(s.mismatches_json,'[]'),
		(SELECT COUNT(*) FROM laps l WHERE l.session_id = s.id)
		FROM sessions s JOIN events e ON e.id = s.event_id
		WHERE s.synced_at IS NOT NULL
		ORDER BY e.date_start DESC, e.code, s.class, s.date`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LibraryEntry
	index := map[string]int{}
	for rows.Next() {
		var e LibraryEntry
		var key, date, mm string
		var laps int
		if err := rows.Scan(&e.Year, &e.Code, &e.Name, &e.Class, &e.Date, &e.Circuit, &key, &date, &mm, &laps); err != nil {
			return nil, err
		}
		id := fmt.Sprintf("%d/%s/%s", e.Year, e.Code, e.Class)
		i, ok := index[id]
		if !ok {
			e.Name = TitleCase(e.Name)
			out = append(out, e)
			i = len(out) - 1
			index[id] = i
		}
		out[i].Sessions = append(out[i].Sessions, key)
		out[i].Laps += laps
		if mm != "[]" && mm != "null" && mm != "" {
			out[i].Mismatches++
		}
	}
	return out, rows.Err()
}

// ClassStatus summarises what is stored for one event and class.
type ClassStatus struct {
	Sessions   int `json:"sessions"`
	WithLaps   int `json:"with_laps"`
	Mismatches int `json:"mismatches"`
}

// LocalStatus returns, for one season, stored sessions per event code and class.
func (s *Store) LocalStatus(ctx context.Context, year int) (map[string]map[string]ClassStatus, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.code, s.class, COUNT(*), SUM(s.has_analysis),
		SUM(CASE WHEN COALESCE(s.mismatches_json,'[]') IN ('[]','null','') THEN 0 ELSE 1 END)
		FROM sessions s JOIN events e ON e.id = s.event_id
		WHERE e.year = ? AND s.synced_at IS NOT NULL GROUP BY e.code, s.class`, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]ClassStatus{}
	for rows.Next() {
		var code, class string
		var st ClassStatus
		if err := rows.Scan(&code, &class, &st.Sessions, &st.WithLaps, &st.Mismatches); err != nil {
			return nil, err
		}
		if out[code] == nil {
			out[code] = map[string]ClassStatus{}
		}
		out[code][class] = st
	}
	return out, rows.Err()
}

// EventData is the dashboard's view of one event in one class.
type EventData struct {
	Year     int                     `json:"year"`
	Code     string                  `json:"code"`
	Name     string                  `json:"name"`
	Class    string                  `json:"class"`
	Circuit  string                  `json:"circuit"`
	Place    string                  `json:"place"`
	Country  string                  `json:"country"`
	Date     string                  `json:"date"`
	Classes  []string                `json:"classes"`
	Order    []string                `json:"order"`
	Sessions map[string]*SessionData `json:"sessions"`
}

type SessionData struct {
	Label      string            `json:"label"`
	Date       string            `json:"date"`
	Condition  map[string]string `json:"condition"`
	Mismatches []string          `json:"mismatches"`
	Riders     []RiderData       `json:"riders"`
	// Laps is a JSON array of
	// [rider, lap, ms, t1, t2, t3, t4, top speed, cancelled, pit, run, front tyre, rear tyre].
	// It is encoded while the rows are read, because a value per field costs far more memory.
	Laps json.RawMessage `json:"laps"`
}

type RiderData struct {
	N      int     `json:"n"`
	Name   string  `json:"name"`
	Team   string  `json:"team"`
	Make   string  `json:"make"`
	Nation string  `json:"nation"`
	Pos    *int    `json:"pos"`
	Status string  `json:"status"`
	Time   string  `json:"time,omitempty"`
	Gap    string  `json:"gap,omitempty"`
	Points float64 `json:"points,omitempty"`
}

func (s *Store) EventData(ctx context.Context, year int, code, class string) (*EventData, error) {
	var eventID string
	d := &EventData{Year: year, Code: code, Class: class, Sessions: map[string]*SessionData{}}
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, COALESCE(circuit,''), COALESCE(place,''), COALESCE(country,''), COALESCE(date_start,'')
		FROM events WHERE year=? AND code=? ORDER BY updated_at DESC LIMIT 1`, year, code).
		Scan(&eventID, &d.Name, &d.Circuit, &d.Place, &d.Country, &d.Date)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Name = TitleCase(d.Name)

	crow, err := s.DB.QueryContext(ctx, `SELECT DISTINCT class FROM sessions WHERE event_id=? AND synced_at IS NOT NULL`, eventID)
	if err != nil {
		return nil, err
	}
	for crow.Next() {
		var c string
		crow.Scan(&c)
		d.Classes = append(d.Classes, c)
	}
	crow.Close()
	sort.Slice(d.Classes, func(i, j int) bool { return ClassRank(d.Classes[i]) < ClassRank(d.Classes[j]) })

	srows, err := s.DB.QueryContext(ctx, `SELECT id, key, type, number, COALESCE(date,''), COALESCE(condition_json,'{}'), COALESCE(mismatches_json,'[]')
		FROM sessions WHERE event_id=? AND class=? AND synced_at IS NOT NULL ORDER BY date`, eventID, class)
	if err != nil {
		return nil, err
	}
	type sref struct{ id, key string }
	var refs []sref
	for srows.Next() {
		var id, key, typ, date, cond, mm string
		var number *int
		if err := srows.Scan(&id, &key, &typ, &number, &date, &cond, &mm); err != nil {
			srows.Close()
			return nil, err
		}
		sd := &SessionData{Label: SessionLabel(typ, number), Date: date, Riders: []RiderData{}, Laps: json.RawMessage("[")}
		json.Unmarshal([]byte(cond), &sd.Condition)
		json.Unmarshal([]byte(mm), &sd.Mismatches)
		d.Sessions[key] = sd
		d.Order = append(d.Order, key)
		refs = append(refs, sref{id, key})
	}
	srows.Close()
	if len(refs) == 0 {
		return nil, ErrNotFound
	}
	for _, r := range refs {
		sd := d.Sessions[r.key]
		results, err := s.Results(ctx, r.id)
		if err != nil {
			return nil, err
		}
		for _, x := range results {
			sd.Riders = append(sd.Riders, RiderData{N: x.RiderNumber, Name: x.RiderName, Team: x.Team, Make: x.Constructor,
				Nation: x.Country, Pos: x.Position, Status: x.Status, Time: x.Time, Gap: x.GapFirst, Points: x.Points})
		}
		if sd.Laps, err = s.appendLaps(ctx, sd.Laps, r.id); err != nil {
			return nil, err
		}
	}
	for _, sd := range d.Sessions {
		sd.Laps = append(sd.Laps, ']')
	}
	return d, nil
}

// appendLaps adds a session's laps to an open JSON array.
func (s *Store) appendLaps(ctx context.Context, out []byte, sessionID string) ([]byte, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT rider_number, lap, time_ms, t1_ms, t2_ms, t3_ms, t4_ms, top_speed,
		cancelled, pit, run, COALESCE(front_tyre,''), COALESCE(rear_tyre,'') FROM laps WHERE session_id=? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var n, lap, ms, run int64
	var sectors [4]sql.NullInt64
	var speed sql.NullFloat64
	var cancelled, pit bool
	var front, rear string
	for rows.Next() {
		if err := rows.Scan(&n, &lap, &ms, &sectors[0], &sectors[1], &sectors[2], &sectors[3], &speed,
			&cancelled, &pit, &run, &front, &rear); err != nil {
			return nil, err
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(out, '[')
		for _, v := range [...]int64{n, lap, ms} {
			out = append(strconv.AppendInt(out, v, 10), ',')
		}
		for _, v := range sectors {
			if v.Valid {
				out = append(strconv.AppendInt(out, v.Int64, 10), ',')
			} else {
				out = append(out, "null,"...)
			}
		}
		if speed.Valid {
			out = append(strconv.AppendFloat(out, speed.Float64, 'f', -1, 64), ',')
		} else {
			out = append(out, "null,"...)
		}
		for _, v := range [...]int64{b2i(cancelled), b2i(pit), run} {
			out = append(strconv.AppendInt(out, v, 10), ',')
		}
		tyres, err := json.Marshal([2]string{front, rear})
		if err != nil {
			return nil, err
		}
		out = append(out, tyres[1:]...) // the tyres close the lap's array
	}
	return out, rows.Err()
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

var sessionNames = map[string]string{
	"FP": "Free Practice", "PR": "Practice", "P": "Practice", "Q": "Qualifying",
	"SPR": "Sprint", "WUP": "Warm-up", "RAC": "Race", "WU": "Warm-up",
}

// SessionLabel turns an API session type and number into a readable name.
func SessionLabel(typ string, number *int) string {
	name := sessionNames[typ]
	if name == "" {
		name = typ
	}
	if number != nil {
		return fmt.Sprintf("%s %d", name, *number)
	}
	return name
}

// ClassRank orders classes from the top class down.
func ClassRank(c string) int {
	switch strings.ToLower(c) {
	case "motogp":
		return 0
	case "moto2":
		return 1
	case "moto3":
		return 2
	case "motoe":
		return 3
	}
	return 9
}

var smallWords = map[string]bool{"of": true, "de": true, "la": true, "del": true, "di": true, "the": true, "and": true}

// TitleCase turns "GRAN PREMIO D'ITALIA" into "Gran Premio d'Italia".
func TitleCase(s string) string {
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		switch {
		case i > 0 && smallWords[w]:
		case strings.HasPrefix(w, "d'") && len(w) > 2:
			words[i] = "d'" + strings.ToUpper(w[2:3]) + w[3:]
		default:
			r := []rune(w)
			r[0] = []rune(strings.ToUpper(string(r[0])))[0]
			words[i] = string(r)
		}
	}
	return strings.Join(words, " ")
}
