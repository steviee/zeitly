package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// Device is a computer running the agent.
type Device struct {
	ID           int64
	Hostname     string
	SSHHost      string
	SSHUser      string
	AgentVersion string
	LastSeen     time.Time // zero time: never seen
	AutoUpdates  bool
	Packaged     bool // installed from a package: no self-update
	Parts        []protocol.PartStatus
}

const deviceCols = `id, hostname, ssh_host, ssh_user, agent_version, last_seen, auto_updates, packaged, parts_json`

func scanDevice(sc interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var seen int64
	var parts string
	err := sc.Scan(&d.ID, &d.Hostname, &d.SSHHost, &d.SSHUser, &d.AgentVersion, &seen, &d.AutoUpdates, &d.Packaged, &parts)
	if err != nil {
		return d, err
	}
	if seen > 0 {
		d.LastSeen = time.Unix(seen, 0)
	}
	_ = json.Unmarshal([]byte(parts), &d.Parts)
	return d, nil
}

// CreateDevice creates a device. tokenHash is the SHA-256 of the device token.
func (s *Store) CreateDevice(hostname, sshHost, sshUser, tokenHash string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO device(hostname, ssh_host, ssh_user, token_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		hostname, sshHost, sshUser, tokenHash, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeviceByToken returns the device for a token hash.
func (s *Store) DeviceByToken(tokenHash string) (Device, error) {
	d, err := scanDevice(s.db.QueryRow(`SELECT `+deviceCols+` FROM device WHERE token_hash = ?`, tokenHash))
	return d, notFound(err)
}

// GetDevice returns a device.
func (s *Store) GetDevice(id int64) (Device, error) {
	d, err := scanDevice(s.db.QueryRow(`SELECT `+deviceCols+` FROM device WHERE id = ?`, id))
	return d, notFound(err)
}

// ListDevices returns all devices ordered by name.
func (s *Store) ListDevices() ([]Device, error) {
	rows, err := s.db.Query(`SELECT ` + deviceCols + ` FROM device ORDER BY hostname COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeviceSeen stores what a sync reports about the device.
func (s *Store) DeviceSeen(id int64, hostname, version string, parts []protocol.PartStatus, now time.Time) error {
	b, err := json.Marshal(parts)
	if err != nil {
		return err
	}
	if parts == nil {
		// Without new part states, keep the last known ones.
		_, err = s.db.Exec(`UPDATE device SET hostname = COALESCE(NULLIF(?, ''), hostname), agent_version = ?, last_seen = ? WHERE id = ?`,
			hostname, version, now.Unix(), id)
		return err
	}
	_, err = s.db.Exec(`UPDATE device SET hostname = COALESCE(NULLIF(?, ''), hostname), agent_version = ?, last_seen = ?, parts_json = ? WHERE id = ?`,
		hostname, version, now.Unix(), string(b), id)
	return err
}

// SetPackaged stores whether the device's agent comes from a package.
func (s *Store) SetPackaged(id int64, on bool) error {
	_, err := s.db.Exec(`UPDATE device SET packaged = ? WHERE id = ?`, b2i(on), id)
	return err
}

// SetAutoUpdates switches "Automatic updates" for a device.
func (s *Store) SetAutoUpdates(id int64, on bool) error {
	_, err := s.db.Exec(`UPDATE device SET auto_updates = ? WHERE id = ?`, b2i(on), id)
	return err
}

// SetDeviceToken replaces the token hash (fresh installation).
func (s *Store) SetDeviceToken(id int64, tokenHash string) error {
	_, err := s.db.Exec(`UPDATE device SET token_hash = ? WHERE id = ?`, tokenHash, id)
	return err
}

// DeleteDevice deletes a device with its accounts, events and minutes.
// A pending uninstall command is deleted too, so that a device created
// later with the same ID does not inherit it.
func (s *Store) DeleteDevice(id int64) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM device WHERE id = ?`, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM setting WHERE key = ?`, fmt.Sprintf("device_uninstall_%d", id))
		return err
	})
}

// --- Accounts ---------------------------------------------------------------------

// Account is a user account on a device.
type Account struct {
	DeviceID int64
	UID      int
	Username string
	Shell    string
	PersonID *int64 // nil = unmanaged
	Decided  bool   // false = new, not assigned yet
}

// SetAccounts reconciles a device's accounts with the agent's report. The
// assignment is keyed by UID: renamed accounts keep it, new accounts are
// unmanaged, vanished ones are removed.
func (s *Store) SetAccounts(deviceID int64, accounts []protocol.Account) error {
	return s.tx(func(tx *sql.Tx) error {
		keep := map[int]bool{}
		for _, a := range accounts {
			keep[a.UID] = true
			if _, err := tx.Exec(`INSERT INTO account(device_id, uid, username, shell) VALUES (?, ?, ?, ?)
				ON CONFLICT(device_id, uid) DO UPDATE SET username = excluded.username, shell = excluded.shell`,
				deviceID, a.UID, a.Username, a.Shell); err != nil {
				return err
			}
		}
		rows, err := tx.Query(`SELECT uid FROM account WHERE device_id = ?`, deviceID)
		if err != nil {
			return err
		}
		var gone []int
		for rows.Next() {
			var uid int
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return err
			}
			if !keep[uid] {
				gone = append(gone, uid)
			}
		}
		rows.Close()
		for _, uid := range gone {
			if _, err := tx.Exec(`DELETE FROM account WHERE device_id = ? AND uid = ?`, deviceID, uid); err != nil {
				return err
			}
		}
		return nil
	})
}

// AssignAccount assigns an account to a person (nil = unmanaged).
func (s *Store) AssignAccount(deviceID int64, uid int, personID *int64) error {
	res, err := s.db.Exec(`UPDATE account SET person_id = ?, decided = 1 WHERE device_id = ? AND uid = ?`,
		nullInt64(personID), deviceID, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) queryAccounts(where string, args ...any) ([]Account, error) {
	rows, err := s.db.Query(`SELECT device_id, uid, username, shell, person_id, decided FROM account WHERE `+where+` ORDER BY device_id, uid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var pid sql.NullInt64
		if err := rows.Scan(&a.DeviceID, &a.UID, &a.Username, &a.Shell, &pid, &a.Decided); err != nil {
			return nil, err
		}
		if pid.Valid {
			id := pid.Int64
			a.PersonID = &id
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Accounts returns a device's accounts.
func (s *Store) Accounts(deviceID int64) ([]Account, error) {
	return s.queryAccounts(`device_id = ?`, deviceID)
}

// PersonAccounts returns a person's accounts on all devices.
func (s *Store) PersonAccounts(personID int64) ([]Account, error) {
	return s.queryAccounts(`person_id = ?`, personID)
}

// --- Events -------------------------------------------------------------------

// Event is a stored event. Kind and Data are structured (see
// protocol.Event); the web UI renders them per language.
type Event struct {
	ID       int64
	DeviceID int64
	Kind     string
	At       time.Time
	Data     map[string]string
}

// AddEvents stores a device's events; duplicate IDs are ignored.
func (s *Store) AddEvents(deviceID int64, events []protocol.Event) error {
	if len(events) == 0 {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		for _, e := range events {
			b, err := json.Marshal(e.Data)
			if err != nil {
				return err
			}
			if e.Data == nil {
				b = []byte("{}")
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO event(device_id, ext_id, kind, at, data_json) VALUES (?, ?, ?, ?, ?)`,
				deviceID, e.ID, e.Kind, e.At, string(b)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Events returns a device's latest events (deviceID 0 = all), newest first.
func (s *Store) Events(deviceID int64, limit int) ([]Event, error) {
	q := `SELECT id, device_id, kind, at, data_json FROM event`
	var args []any
	if deviceID != 0 {
		q += ` WHERE device_id = ?`
		args = append(args, deviceID)
	}
	q += ` ORDER BY at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var at int64
		var data string
		if err := rows.Scan(&e.ID, &e.DeviceID, &e.Kind, &at, &data); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		_ = json.Unmarshal([]byte(data), &e.Data)
		out = append(out, e)
	}
	return out, rows.Err()
}
