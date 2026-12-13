package store

import (
	"database/sql"
	"sort"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
)

// KeepMinutes is how long per-minute data is kept; after that only daily totals remain.
const KeepMinutes = 30 * 24 * time.Hour

// TotalKey is the app key of the total time in usage_day.
const TotalKey = "_total"

// RecordMinutes stores a device's reported minutes. Repeated deliveries of
// the same (device, UID, minute) change nothing.
func (s *Store) RecordMinutes(deviceID int64, reports []protocol.MinuteReport) error {
	if len(reports) == 0 {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		persons := map[int]any{}
		for _, r := range reports {
			pid, ok := persons[r.UID]
			if !ok {
				var p sql.NullInt64
				err := tx.QueryRow(`SELECT person_id FROM account WHERE device_id = ? AND uid = ?`, deviceID, r.UID).Scan(&p)
				if err != nil && err != sql.ErrNoRows {
					return err
				}
				if p.Valid {
					pid = p.Int64
				}
				persons[r.UID] = pid
			}
			minute := r.Minute - r.Minute%60
			if _, err := tx.Exec(`INSERT OR IGNORE INTO usage_minute(device_id, uid, minute, person_id) VALUES (?, ?, ?, ?)`,
				deviceID, r.UID, minute, pid); err != nil {
				return err
			}
			for key, name := range r.Apps {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO usage_minute_app(device_id, uid, minute, app_key, person_id) VALUES (?, ?, ?, ?, ?)`,
					deviceID, r.UID, minute, key, pid); err != nil {
					return err
				}
				if name == "" {
					name = key
				}
				if _, err := tx.Exec(`INSERT INTO app(key, name) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET name = excluded.name`, key, name); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// dayEnd returns the start of the next day (same wall time, DST-safe).
func dayEnd(dayStart time.Time) time.Time { return dayStart.AddDate(0, 0, 1) }

// PersonDay returns a person's used and granted minutes for the day
// starting at dayStart. Parallel minutes on several devices count once.
func (s *Store) PersonDay(personID int64, dayStart time.Time) (usedMin, grantedMin int, err error) {
	from, to := dayStart.Unix(), dayEnd(dayStart).Unix()
	err = s.db.QueryRow(`SELECT
		(SELECT COUNT(DISTINCT minute) FROM usage_minute WHERE person_id = ? AND minute >= ? AND minute < ?) +
		(SELECT COALESCE(SUM(minutes), 0) FROM usage_day WHERE person_id = ? AND app_key = ? AND day_start >= ? AND day_start < ?)`,
		personID, from, to, personID, TotalKey, from, to).Scan(&usedMin)
	if err != nil {
		return 0, 0, err
	}
	err = s.db.QueryRow(`SELECT COALESCE(SUM(minutes), 0) FROM "grant" WHERE person_id = ? AND day_start >= ? AND day_start < ?`,
		personID, from, to).Scan(&grantedMin)
	return usedMin, grantedMin, err
}

// AppMinutes is the usage of one app.
type AppMinutes struct {
	Key, Name string
	Minutes   int
}

// AppUsage returns a person's minutes per app in [from, to), most first.
// The same app on two devices in the same minute counts once.
func (s *Store) AppUsage(personID int64, from, to time.Time) ([]AppMinutes, error) {
	rows, err := s.db.Query(`
		SELECT k, COALESCE(a.name, k), SUM(n) FROM (
			SELECT app_key AS k, COUNT(DISTINCT minute) AS n FROM usage_minute_app
				WHERE person_id = ? AND minute >= ? AND minute < ? GROUP BY app_key
			UNION ALL
			SELECT app_key, SUM(minutes) FROM usage_day
				WHERE person_id = ? AND app_key <> ? AND day_start >= ? AND day_start < ? GROUP BY app_key
		) LEFT JOIN app a ON a.key = k
		GROUP BY k ORDER BY SUM(n) DESC, k`,
		personID, from.Unix(), to.Unix(), personID, TotalKey, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppMinutes
	for rows.Next() {
		var m AppMinutes
		if err := rows.Scan(&m.Key, &m.Name, &m.Minutes); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// NoAppMinutes returns how many of a person's minutes in [from, to) have no
// app at all on any device (the agent saw use but no app it could name).
// Only per-minute data counts, so days older than KeepMinutes add nothing.
func (s *Store) NoAppMinutes(personID int64, from, to time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(DISTINCT m.minute) FROM usage_minute m
		WHERE m.person_id = ? AND m.minute >= ? AND m.minute < ?
		AND NOT EXISTS (SELECT 1 FROM usage_minute_app a WHERE a.person_id = m.person_id AND a.minute = m.minute)`,
		personID, from.Unix(), to.Unix()).Scan(&n)
	return n, err
}

// DayTotal is the total time of one day.
type DayTotal struct {
	DayStart time.Time
	Minutes  int
}

// DailyTotals returns the total time per day for the days days up to and
// including the day of now (oldest first, days without usage as 0).
func (s *Store) DailyTotals(personID int64, resetHHMM string, now time.Time, days int) ([]DayTotal, error) {
	start := budget.DayStart(now, resetHHMM)
	out := make([]DayTotal, days)
	for i := 0; i < days; i++ {
		ds := start.AddDate(0, 0, i-days+1)
		used, _, err := s.PersonDay(personID, ds)
		if err != nil {
			return nil, err
		}
		out[i] = DayTotal{DayStart: ds, Minutes: used}
	}
	return out, nil
}

// HourTotal is the time used in one clock hour.
type HourTotal struct {
	Start   time.Time
	Minutes int
}

// HourlyTotals returns a person's minutes per clock hour from the local
// midnight before now up to the next midnight (24 hours, 23 or 25 on DST
// days). Parallel minutes on several devices count once.
func (s *Store) HourlyTotals(personID int64, now time.Time) ([]HourTotal, error) {
	y, m, d := now.Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	to := from.AddDate(0, 0, 1)
	var out []HourTotal
	for h := from; h.Before(to); h = h.Add(time.Hour) {
		out = append(out, HourTotal{Start: h})
	}
	rows, err := s.db.Query(`SELECT DISTINCT minute FROM usage_minute WHERE person_id = ? AND minute >= ? AND minute < ?`,
		personID, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var minute int64
		if err := rows.Scan(&minute); err != nil {
			return nil, err
		}
		if i := int((minute - from.Unix()) / 3600); i >= 0 && i < len(out) {
			out[i].Minutes++
		}
	}
	return out, rows.Err()
}

// LastActivity is a person's most recently reported minute.
type LastActivity struct {
	DeviceID int64
	Hostname string
	Minute   time.Time
	Apps     []string // display names
}

// LastActivity returns a person's latest minute (nil if there is none).
func (s *Store) LastActivity(personID int64) (*LastActivity, error) {
	var la LastActivity
	var minute int64
	err := s.db.QueryRow(`SELECT m.device_id, d.hostname, m.minute FROM usage_minute m JOIN device d ON d.id = m.device_id
		WHERE m.person_id = ? ORDER BY m.minute DESC LIMIT 1`, personID).Scan(&la.DeviceID, &la.Hostname, &minute)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	la.Minute = time.Unix(minute, 0)
	rows, err := s.db.Query(`SELECT COALESCE(a.name, u.app_key) FROM usage_minute_app u LEFT JOIN app a ON a.key = u.app_key
		WHERE u.person_id = ? AND u.device_id = ? AND u.minute = ? ORDER BY 1`, personID, la.DeviceID, minute)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		la.Apps = append(la.Apps, n)
	}
	return &la, rows.Err()
}

// Compact folds minutes older than 30 days into daily totals per person
// and deletes them. Minutes without a person are just deleted.
func (s *Store) Compact(now time.Time) error {
	cutoff := now.Add(-KeepMinutes).Unix()
	persons, err := s.ListPersons()
	if err != nil {
		return err
	}
	reset := map[int64]string{}
	for _, p := range persons {
		reset[p.ID] = p.ResetHHMM
	}
	return s.tx(func(tx *sql.Tx) error {
		type dayKey struct {
			person int64
			day    int64
			app    string
		}
		sums := map[dayKey]int{}
		add := func(query, app string) error {
			rows, err := tx.Query(query, cutoff)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var pid, minute int64
				var key string
				if err := rows.Scan(&pid, &minute, &key); err != nil {
					return err
				}
				if app != "" {
					key = app
				}
				ds := budget.DayStart(time.Unix(minute, 0), reset[pid]).Unix()
				sums[dayKey{pid, ds, key}]++
			}
			return rows.Err()
		}
		if err := add(`SELECT DISTINCT person_id, minute, '' FROM usage_minute WHERE person_id IS NOT NULL AND minute < ?`, TotalKey); err != nil {
			return err
		}
		if err := add(`SELECT DISTINCT person_id, minute, app_key FROM usage_minute_app WHERE person_id IS NOT NULL AND minute < ?`, ""); err != nil {
			return err
		}
		keys := make([]dayKey, 0, len(sums))
		for k := range sums {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i].day < keys[j].day })
		for _, k := range keys {
			if _, err := tx.Exec(`INSERT INTO usage_day(person_id, day_start, app_key, minutes) VALUES (?, ?, ?, ?)
				ON CONFLICT(person_id, day_start, app_key) DO UPDATE SET minutes = minutes + excluded.minutes`,
				k.person, k.day, k.app, sums[k]); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM usage_minute WHERE minute < ?`, cutoff); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM usage_minute_app WHERE minute < ?`, cutoff)
		return err
	})
}
