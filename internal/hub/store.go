// Package hub is firelink, the hub: it keeps the fleet's state, folds
// conversations into turns, decides who answers first and routes requests
// between clients and machines (docs/architecture.md §5.4).
package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const schema = `
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS devices (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  role INTEGER NOT NULL,
  token_hash BLOB NOT NULL UNIQUE,
  platform TEXT NOT NULL DEFAULT '',
  created_ms INTEGER NOT NULL,
  last_seen_ms INTEGER NOT NULL DEFAULT 0,
  revoked INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS pair_codes (
  code_hash BLOB PRIMARY KEY,
  role INTEGER NOT NULL,
  name TEXT NOT NULL,
  expires_ms INTEGER NOT NULL
);
-- Fleet objects (machine, env, session, interaction), protobuf-encoded.
-- rev is the global fleet revision of the last change; deleted rows are
-- tombstones kept for clients catching up.
CREATE TABLE IF NOT EXISTS objects (
  kind TEXT NOT NULL,
  key TEXT NOT NULL,
  rev INTEGER NOT NULL,
  data BLOB,
  deleted INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (kind, key)
);
CREATE INDEX IF NOT EXISTS objects_rev ON objects (rev);
-- Transcript items per session, contiguous seq from 1.
CREATE TABLE IF NOT EXISTS items (
  skey TEXT NOT NULL,
  seq INTEGER NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (skey, seq)
);
CREATE TABLE IF NOT EXISTS turns (
  skey TEXT NOT NULL,
  turn_id TEXT NOT NULL,
  seq_from INTEGER NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (skey, turn_id)
);
CREATE INDEX IF NOT EXISTS turns_seq ON turns (skey, seq_from);
-- Where the hub's copy of each session's transcript ends.
CREATE TABLE IF NOT EXISTS streams (
  skey TEXT PRIMARY KEY,
  history TEXT NOT NULL,
  cursor TEXT NOT NULL,
  next_seq INTEGER NOT NULL
);
-- Push tokens, one per device; prefs is a PushPrefs message.
CREATE TABLE IF NOT EXISTS push_targets (
  device_id TEXT PRIMARY KEY,
  platform INTEGER NOT NULL,
  token TEXT NOT NULL UNIQUE,
  app_id TEXT NOT NULL DEFAULT '',
  prefs BLOB,
  updated_ms INTEGER NOT NULL,
  sandbox INTEGER NOT NULL DEFAULT 0
);
-- iPhones' Live Activity tokens, one row per device (live_activity.go).
CREATE TABLE IF NOT EXISTS live_activities (
  device_id TEXT PRIMARY KEY,
  app_id TEXT NOT NULL,
  sandbox INTEGER NOT NULL DEFAULT 0,
  start_token TEXT NOT NULL DEFAULT '',
  update_token TEXT NOT NULL DEFAULT '',
  updated_ms INTEGER NOT NULL
);

-- Persona images, one per model family (docs/protocol.md §5.3); the
-- fleet has their descriptions as "persona" objects.
CREATE TABLE IF NOT EXISTS persona_images (
  family TEXT PRIMARY KEY,
  id TEXT NOT NULL,
  mime TEXT NOT NULL,
  data BLOB NOT NULL
);

-- Links to remote hubs this hub chains (docs/architecture.md §11.2), by
-- their name in config.toml: dropped or not, and how they went last.
CREATE TABLE IF NOT EXISTS links (
  name TEXT PRIMARY KEY,
  off INTEGER NOT NULL DEFAULT 0,
  remote_hub_id TEXT NOT NULL DEFAULT '',
  remote_hub_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  since_ms INTEGER NOT NULL DEFAULT 0,
  waiting INTEGER NOT NULL DEFAULT 0
);
`

// columns added after a table was first made: table, column, definition.
var columns = [][3]string{
	{"push_targets", "sandbox", "INTEGER NOT NULL DEFAULT 0"},
	// What a hublink token may reach (LinkScope, JSON).
	{"devices", "scope", "TEXT NOT NULL DEFAULT ''"},
	{"pair_codes", "scope", "TEXT NOT NULL DEFAULT ''"},
	{"links", "waiting", "INTEGER NOT NULL DEFAULT 0"},
}

// Object kinds in the fleet feed.
const (
	kindMachine     = "machine"
	kindEnv         = "env"
	kindSession     = "session"
	kindInteraction = "interaction"
	kindPersona     = "persona"
	kindProject     = "project"
	kindTask        = "task"
)

// Store is the hub's SQLite database. Writes are serialized by the caller.
type Store struct {
	db   *sql.DB
	path string
}

// OpenStore opens (and creates) the database.
func OpenStore(path string) (*Store, error) { return openStore(path, false) }

// OpenServerStore backs up and migrates a legacy fleet before applying any
// other schema upgrades. Online administrative commands use OpenStore.
func OpenServerStore(path string) (*Store, error) { return openStore(path, true) }

func openStore(path string, server bool) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; reads are short
	s := &Store{db: db, path: path}
	if err := s.initialize(server); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initialize(server bool) error {
	split, merge := false, false
	if server {
		var err error
		if split, err = s.prepareProjectSplit(); err != nil {
			return err
		}
		if merge, err = s.prepareProjectFilesMerge(); err != nil {
			return err
		}
	}
	if err := s.prepareCommands(); err != nil {
		return fmt.Errorf("backing up commands: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema + ledgerSchema + pluginAuditSchema + commandSchema + teamSchema + workerSchema); err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	for _, c := range columns {
		if err := addColumn(tx, c[0], c[1], c[2]); err != nil {
			return fmt.Errorf("schema: %s.%s: %w", c[0], c[1], err)
		}
	}
	if split {
		if err := splitProjects(tx); err != nil {
			return fmt.Errorf("project migration: %w", err)
		}
	}
	if merge {
		if err := mergeProjectsByFilesEnv(tx); err != nil {
			return fmt.Errorf("project files env migration: %w", err)
		}
	}
	return tx.Commit()
}

// addColumn adds a column to a table made by an older hub.
func addColumn(db *sql.Tx, table, column, def string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + def)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// Meta reads a meta value, "" if unset.
func (s *Store) Meta(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Init sets the hub id and name on first use and returns them.
func (s *Store) Init(name string) (id, hubName string, err error) {
	id, err = s.Meta("hub_id")
	if err != nil {
		return "", "", err
	}
	if id == "" {
		b := make([]byte, 7)
		rand.Read(b)
		id = strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))[:10]
		if err := s.SetMeta("hub_id", id); err != nil {
			return "", "", err
		}
	}
	if name != "" {
		if err := s.SetMeta("hub_name", name); err != nil {
			return "", "", err
		}
	}
	hubName, err = s.Meta("hub_name")
	if hubName == "" {
		hubName = "firelink"
	}
	return id, hubName, err
}

// --- fleet objects

// Rev is the current fleet revision.
func (s *Store) Rev() (uint64, error) {
	v, err := s.Meta("rev")
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.ParseUint(v, 10, 64)
}

// Put writes changed objects under one new revision and returns it.
// A nil message deletes (tombstones) the object.
func (s *Store) Put(changes []Change) (uint64, error) {
	return s.put(changes, nil)
}

func (s *Store) put(changes []Change, write func(*sql.Tx) error) (uint64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rev, err := nextFleetRevision(tx)
	if err != nil {
		return 0, err
	}
	if err := storeFleetChanges(tx, changes, rev); err != nil {
		return 0, err
	}
	if write != nil {
		if err := write(tx); err != nil {
			return 0, err
		}
	}
	return rev, tx.Commit()
}

func nextFleetRevision(tx *sql.Tx) (uint64, error) {
	var current uint64
	err := tx.QueryRow("SELECT value FROM meta WHERE key='rev'").Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	return current + 1, err
}

func storeFleetChanges(tx *sql.Tx, changes []Change, rev uint64) error {
	for _, c := range changes {
		var data []byte
		deleted := 0
		if c.Msg == nil {
			deleted = 1
		} else {
			var err error
			if data, err = proto.Marshal(c.Msg); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO objects (kind, key, rev, data, deleted) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (kind, key) DO UPDATE SET rev = excluded.rev, data = excluded.data, deleted = excluded.deleted`,
			c.Kind, c.Key, rev, data, deleted); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO changes(rev,kind,key,deleted,data) VALUES(?,?,?,?,?)", rev, c.Kind, c.Key, deleted, data); err != nil {
			return err
		}
		if err := storeLedgerFleetObject(tx, c, data, rev); err != nil {
			return err
		}
	}
	_, err := tx.Exec("INSERT INTO meta (key,value) VALUES ('rev',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", strconv.FormatUint(rev, 10))
	return err
}

// Change is one object write.
type Change struct {
	Kind string
	Key  string
	Msg  proto.Message // nil: delete
}

// Object is a stored fleet object.
type Object struct {
	Kind    string
	Key     string
	Rev     uint64
	Data    []byte
	Deleted bool
}

// Since returns objects changed after rev (all live objects if rev is 0).
func (s *Store) Since(rev uint64) ([]Object, error) {
	return fleetObjects(s.db, rev)
}

func fleetObjects(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, rev uint64) ([]Object, error) {
	q := `SELECT kind, key, rev, data, deleted FROM objects WHERE rev > ? ORDER BY rev`
	if rev == 0 {
		q = `SELECT kind, key, rev, data, deleted FROM objects WHERE rev > ? AND deleted = 0 ORDER BY rev`
	}
	rows, err := db.Query(q, rev)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		var o Object
		var del int
		if err := rows.Scan(&o.Kind, &o.Key, &o.Rev, &o.Data, &del); err != nil {
			return nil, err
		}
		o.Deleted = del != 0
		out = append(out, o)
	}
	return out, rows.Err()
}

// Load returns all live objects of a kind.
func (s *Store) Load(kind string) ([]Object, error) {
	rows, err := s.db.Query(`SELECT kind, key, rev, data FROM objects WHERE kind = ? AND deleted = 0`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		var o Object
		if err := rows.Scan(&o.Kind, &o.Key, &o.Rev, &o.Data); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// PruneTombstones drops tombstones older than the given revision
// window; clients behind it get a full snapshot.
func (s *Store) PruneTombstones(keepRevs uint64) error {
	rev, err := s.Rev()
	if err != nil || rev <= keepRevs {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM objects WHERE deleted = 1 AND rev <= ?`, rev-keepRevs)
	if err == nil {
		err = s.SetMeta("tombstone_floor", strconv.FormatUint(rev-keepRevs, 10))
	}
	return err
}

// TombstoneFloor is the revision below which deletions may be forgotten.
func (s *Store) TombstoneFloor() uint64 {
	v, _ := s.Meta("tombstone_floor")
	n, _ := strconv.ParseUint(v, 10, 64)
	return n
}

// --- persona images

// PutPersonaImage keeps a family's persona image, replacing the one before.
func (s *Store) PutPersonaImage(family, id, mime string, data []byte) error {
	_, err := s.db.Exec(`INSERT INTO persona_images (family, id, mime, data) VALUES (?, ?, ?, ?)
		ON CONFLICT (family) DO UPDATE SET id = excluded.id, mime = excluded.mime, data = excluded.data`, family, id, mime, data)
	return err
}

// PersonaImage returns a family's persona image; nil data when it has none.
func (s *Store) PersonaImage(family string) (id, mime string, data []byte, err error) {
	err = s.db.QueryRow(`SELECT id, mime, data FROM persona_images WHERE family = ?`, family).Scan(&id, &mime, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, nil
	}
	return id, mime, data, err
}

func (s *Store) DeletePersonaImage(family string) error {
	_, err := s.db.Exec(`DELETE FROM persona_images WHERE family = ?`, family)
	return err
}

// --- items and turns

// Stream is the hub's position in a session's transcript.
type Stream struct {
	History string
	Cursor  string
	NextSeq uint64
}

func (s *Store) Stream(skey string) (Stream, error) {
	st := Stream{NextSeq: 1}
	err := s.db.QueryRow(`SELECT history, cursor, next_seq FROM streams WHERE skey = ?`, skey).Scan(&st.History, &st.Cursor, &st.NextSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return Stream{NextSeq: 1}, nil
	}
	return st, err
}

// Streams lists the cursors of every session of a machine, keyed by skey.
func (s *Store) Streams(prefix string) (map[string]Stream, error) {
	rows, err := s.db.Query(`SELECT skey, history, cursor, next_seq FROM streams WHERE skey LIKE ? ESCAPE '\'`, likePrefix(prefix))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Stream{}
	for rows.Next() {
		var k string
		var st Stream
		if err := rows.Scan(&k, &st.History, &st.Cursor, &st.NextSeq); err != nil {
			return nil, err
		}
		out[k] = st
	}
	return out, rows.Err()
}

func likePrefix(p string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(p) + "%"
}

// AppendItems stores items (seq already set), the updated turns and the new
// stream position in one transaction. If reset, the session's previous
// items and turns are dropped first.
func (s *Store) AppendItems(skey string, reset bool, items []*pb.Item, turns []*pb.Turn, st Stream) error {
	return s.appendItems(skey, reset, items, turns, st, nil)
}

func (s *Store) appendItems(skey string, reset bool, items []*pb.Item, turns []*pb.Turn, st Stream, write func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if reset {
		if err := restoreLaunches(tx, skey, turns); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM items WHERE skey = ?`, `DELETE FROM turns WHERE skey = ?`} {
			if _, err := tx.Exec(q, skey); err != nil {
				return err
			}
		}
	}
	for _, it := range items {
		data, err := proto.Marshal(it)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO items (skey, seq, data) VALUES (?, ?, ?)`, skey, it.Seq, data); err != nil {
			return err
		}
	}
	if write != nil {
		if err := write(tx); err != nil {
			return err
		}
	}
	for _, t := range turns {
		data, err := proto.Marshal(t)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO turns (skey, turn_id, seq_from, data) VALUES (?, ?, ?, ?)`, skey, t.TurnId, t.SeqFrom, data); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO streams (skey, history, cursor, next_seq) VALUES (?, ?, ?, ?)
		ON CONFLICT (skey) DO UPDATE SET history = excluded.history, cursor = excluded.cursor, next_seq = excluded.next_seq`,
		skey, st.History, st.Cursor, st.NextSeq); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteStreams drops the items, turns and positions of every session
// whose key starts with prefix (a machine gone with its hub's link).
func (s *Store) DeleteStreams(prefix string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"items", "turns", "streams"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE skey LIKE ? ESCAPE '\'`, likePrefix(prefix)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteStream drops one session's items, turns and position.
func (s *Store) DeleteStream(skey string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"items", "turns", "streams"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE skey = ?`, skey); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Items returns items with from <= seq <= to (to 0: open-ended), up to limit.
func (s *Store) Items(skey string, from, to uint64, limit int) ([]*pb.Item, error) {
	if to == 0 {
		to = ^uint64(0) >> 1
	}
	rows, err := s.db.Query(`SELECT data FROM items WHERE skey = ? AND seq >= ? AND seq <= ? ORDER BY seq LIMIT ?`, skey, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.Item
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		it := &pb.Item{}
		if err := proto.Unmarshal(data, it); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Item returns one item.
func (s *Store) Item(skey string, seq uint64) (*pb.Item, error) {
	items, err := s.Items(skey, seq, seq, 1)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return items[0], nil
}

// Turns returns up to limit turns starting before beforeSeq (0: the latest),
// newest last.
func (s *Store) Turns(skey string, beforeSeq uint64, limit int) ([]*pb.Turn, error) {
	if beforeSeq == 0 {
		beforeSeq = ^uint64(0) >> 1
	}
	rows, err := s.db.Query(`SELECT data FROM turns WHERE skey = ? AND seq_from < ? ORDER BY seq_from DESC LIMIT ?`, skey, beforeSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*pb.Turn
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		t := &pb.Turn{}
		if err := proto.Unmarshal(data, t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// --- devices and pairing

// Device is a paired machine or client.
type Device struct {
	ID       string
	Name     string
	Role     pb.DeviceRole
	Platform string
	Created  time.Time
	LastSeen time.Time
	Revoked  bool
	// A hublink token's scope (LinkScope as JSON); empty for the others.
	Scope string
}

func hashSecret(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// NewSecret returns 32 random bytes, URL-safe base32 without padding.
func NewSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

// CreatePairCode stores a one-time code and returns it.
func (s *Store) CreatePairCode(role pb.DeviceRole, name string, ttl time.Duration) (string, error) {
	return s.CreateScopedPairCode(role, name, "", ttl)
}

// CreateScopedPairCode is CreatePairCode for a device with a scope (a
// hublink token's LinkScope).
func (s *Store) CreateScopedPairCode(role pb.DeviceRole, name, scope string, ttl time.Duration) (string, error) {
	code := NewSecret()
	_, err := s.db.Exec(`INSERT INTO pair_codes (code_hash, role, name, expires_ms, scope) VALUES (?, ?, ?, ?, ?)`,
		hashSecret(code), int(role), name, time.Now().Add(ttl).UnixMilli(), scope)
	return code, err
}

// ErrBadCode is returned for unknown, used or expired pairing codes.
var ErrBadCode = errors.New("invalid or expired pairing code")

// ErrRevoked is returned for the token of a revoked device.
var ErrRevoked = errors.New("device revoked")

// ErrWrongRole is returned for a pairing code of a role the caller does not
// take; the code is left unused.
var ErrWrongRole = errors.New("this code is not for this kind of device")

// RedeemPairCode consumes a code and creates the device with a new token.
func (s *Store) RedeemPairCode(code, platform string) (*Device, string, error) {
	return s.RedeemPairCodeAs(code, platform, nil)
}

// RedeemPairCodeAs is RedeemPairCode for callers that take only some roles:
// a code whose role allow refuses is left unused, with ErrWrongRole.
func (s *Store) RedeemPairCodeAs(code, platform string, allow func(pb.DeviceRole) bool) (*Device, string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	var role int
	var name, scope string
	var expires int64
	err = tx.QueryRow(`SELECT role, name, expires_ms, scope FROM pair_codes WHERE code_hash = ?`, hashSecret(code)).Scan(&role, &name, &expires, &scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrBadCode
	}
	if err != nil {
		return nil, "", err
	}
	if allow != nil && time.Now().UnixMilli() <= expires && !allow(pb.DeviceRole(role)) {
		return nil, "", ErrWrongRole
	}
	if _, err := tx.Exec(`DELETE FROM pair_codes WHERE code_hash = ?`, hashSecret(code)); err != nil {
		return nil, "", err
	}
	if time.Now().UnixMilli() > expires {
		tx.Commit() // still burn it
		return nil, "", ErrBadCode
	}
	dev, token, err := insertPairedDevice(tx, pb.DeviceRole(role), name, platform, scope)
	if err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return dev, token, nil
}

func (s *Store) pairDevice(role pb.DeviceRole, name, platform string) (*Device, string, error) {
	return insertPairedDevice(s.db, role, name, platform, "")
}

func insertPairedDevice(db interface {
	Exec(string, ...any) (sql.Result, error)
}, role pb.DeviceRole, name, platform, scope string) (*Device, string, error) {
	token := NewSecret()
	id := "d" + NewSecret()[:12]
	switch role {
	case pb.DeviceRole_DEVICE_ROLE_MACHINE:
		id = "m" + NewSecret()[:12]
	case pb.DeviceRole_DEVICE_ROLE_HUBLINK:
		id = "l" + NewSecret()[:12]
	}
	now := time.Now()
	if _, err := db.Exec(`INSERT INTO devices (id, name, role, token_hash, platform, created_ms, scope) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, name, role, hashSecret(token), platform, now.UnixMilli(), scope); err != nil {
		return nil, "", err
	}
	return &Device{ID: id, Name: name, Role: role, Platform: platform, Created: now, Scope: scope}, token, nil
}

// DeviceByToken authenticates a token: nil for unknown tokens, ErrRevoked
// for revoked devices.
func (s *Store) DeviceByToken(token string) (*Device, error) {
	d := &Device{}
	var role, revoked int
	var created, seen int64
	err := s.db.QueryRow(`SELECT id, name, role, platform, created_ms, last_seen_ms, revoked, scope FROM devices WHERE token_hash = ?`,
		hashSecret(token)).Scan(&d.ID, &d.Name, &role, &d.Platform, &created, &seen, &revoked, &d.Scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if revoked != 0 {
		return nil, ErrRevoked
	}
	d.Role, d.Created, d.LastSeen = pb.DeviceRole(role), time.UnixMilli(created), time.UnixMilli(seen)
	return d, nil
}

// DeviceByID looks up a device by its id: nil if unknown, ErrRevoked if revoked.
func (s *Store) DeviceByID(id string) (*Device, error) {
	d := &Device{}
	var role, revoked int
	var created, seen int64
	err := s.db.QueryRow(`SELECT id, name, role, platform, created_ms, last_seen_ms, revoked, scope FROM devices WHERE id = ?`,
		id).Scan(&d.ID, &d.Name, &role, &d.Platform, &created, &seen, &revoked, &d.Scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if revoked != 0 {
		return nil, ErrRevoked
	}
	d.Role, d.Created, d.LastSeen = pb.DeviceRole(role), time.UnixMilli(created), time.UnixMilli(seen)
	return d, nil
}

// TouchDevice records that a device connected.
func (s *Store) TouchDevice(id string) error {
	_, err := s.db.Exec(`UPDATE devices SET last_seen_ms = ? WHERE id = ?`, time.Now().UnixMilli(), id)
	return err
}

// Devices lists paired devices.
func (s *Store) Devices() ([]*Device, error) {
	rows, err := s.db.Query(`SELECT id, name, role, platform, created_ms, last_seen_ms, revoked, scope FROM devices ORDER BY created_ms`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Device
	for rows.Next() {
		d := &Device{}
		var role, revoked int
		var created, seen int64
		if err := rows.Scan(&d.ID, &d.Name, &role, &d.Platform, &created, &seen, &revoked, &d.Scope); err != nil {
			return nil, err
		}
		d.Role, d.Created, d.LastSeen, d.Revoked = pb.DeviceRole(role), time.UnixMilli(created), time.UnixMilli(seen), revoked != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

// RevokeDevice disables a device's token and its pushes.
func (s *Store) RevokeDevice(id string) error {
	res, err := s.db.Exec(`UPDATE devices SET revoked = 1 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no device %s", id)
	}
	return s.DeletePushTarget(id)
}

// PushTarget is where a device gets pushes.
type PushTarget struct {
	DeviceID string
	Role     pb.DeviceRole
	Platform pb.PushPlatform
	Token    string
	AppID    string
	Prefs    *pb.PushPrefs
	// APNs: the token is from the sandbox.
	Sandbox bool
}

// PutPushTarget registers a device's token. A token belongs to one device:
// an app paired again takes it over.
func (s *Store) PutPushTarget(t PushTarget) error {
	prefs, err := proto.Marshal(t.Prefs)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM push_targets WHERE token = ? AND device_id != ?`, t.Token, t.DeviceID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO push_targets (device_id, platform, token, app_id, prefs, updated_ms, sandbox) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (device_id) DO UPDATE SET platform = excluded.platform, token = excluded.token, app_id = excluded.app_id,
		prefs = excluded.prefs, updated_ms = excluded.updated_ms, sandbox = excluded.sandbox`,
		t.DeviceID, int(t.Platform), t.Token, t.AppID, prefs, time.Now().UnixMilli(), t.Sandbox); err != nil {
		return err
	}
	return tx.Commit()
}

// DeletePushTarget stops pushes to a device.
func (s *Store) DeletePushTarget(deviceID string) error {
	_, err := s.db.Exec(`DELETE FROM push_targets WHERE device_id = ?`, deviceID)
	return err
}

// PushTargets lists the push targets of devices that are not revoked.
func (s *Store) PushTargets() ([]PushTarget, error) {
	rows, err := s.db.Query(`SELECT p.device_id, d.role, p.platform, p.token, p.app_id, p.prefs, p.sandbox FROM push_targets p
		JOIN devices d ON d.id = p.device_id WHERE d.revoked = 0 ORDER BY p.device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushTarget
	for rows.Next() {
		var t PushTarget
		var platform int
		var prefs []byte
		if err := rows.Scan(&t.DeviceID, &t.Role, &platform, &t.Token, &t.AppID, &prefs, &t.Sandbox); err != nil {
			return nil, err
		}
		t.Platform, t.Prefs = pb.PushPlatform(platform), &pb.PushPrefs{}
		if err := proto.Unmarshal(prefs, t.Prefs); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Ping checks the database.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// Machines returns the hub's machines and their environments, as last
// stored.
func (s *Store) Machines() ([]*pb.Machine, []*pb.Env, error) {
	var ms []*pb.Machine
	var es []*pb.Env
	for _, kind := range []string{kindMachine, kindEnv} {
		objs, err := s.Load(kind)
		if err != nil {
			return nil, nil, err
		}
		for _, o := range objs {
			if kind == kindMachine {
				m := &pb.Machine{}
				if proto.Unmarshal(o.Data, m) == nil {
					ms = append(ms, m)
				}
			} else {
				e := &pb.Env{}
				if proto.Unmarshal(o.Data, e) == nil {
					es = append(es, e)
				}
			}
		}
	}
	return ms, es, nil
}

// --- links to remote hubs (hublink.go)

// LinkRow is what the store keeps of a link to a remote hub.
type LinkRow struct {
	Name string
	// Dropped with `firelink link drop`: not connected, its machines gone.
	Off bool
	// The hub at the other end, once it said hello.
	RemoteID   string
	RemoteName string
	// How it went last: "connected", "offline", "revoked", ...; with the
	// error, and since when.
	Status string
	Error  string
	Since  time.Time
	// Last content-free attention count from the remote hub.
	Waiting uint32
}

// Link returns a link's row; a zero row (with the name) if it has none.
func (s *Store) Link(name string) (LinkRow, error) {
	r := LinkRow{Name: name}
	var off int
	var since, waiting int64
	err := s.db.QueryRow(`SELECT off, remote_hub_id, remote_hub_name, status, error, since_ms, waiting FROM links WHERE name = ?`, name).
		Scan(&off, &r.RemoteID, &r.RemoteName, &r.Status, &r.Error, &since, &waiting)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	r.Off, r.Since, r.Waiting = off != 0, time.UnixMilli(since), uint32(waiting)
	return r, err
}

// Links lists the links the store knows of.
func (s *Store) Links() ([]LinkRow, error) {
	rows, err := s.db.Query(`SELECT name, off, remote_hub_id, remote_hub_name, status, error, since_ms, waiting FROM links ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LinkRow
	for rows.Next() {
		var r LinkRow
		var off int
		var since, waiting int64
		if err := rows.Scan(&r.Name, &off, &r.RemoteID, &r.RemoteName, &r.Status, &r.Error, &since, &waiting); err != nil {
			return nil, err
		}
		r.Off, r.Since, r.Waiting = off != 0, time.UnixMilli(since), uint32(waiting)
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetLinkOff drops a link (off) or brings it back.
func (s *Store) SetLinkOff(name string, off bool) error {
	v := 0
	if off {
		v = 1
	}
	_, err := s.db.Exec(`INSERT INTO links (name, off) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET off = excluded.off`, name, v)
	return err
}

// SetLinkStatus records how a link goes. Its time changes with the status
// only.
func (s *Store) SetLinkStatus(name, status, errText string) error {
	_, err := s.db.Exec(`INSERT INTO links (name, status, error, since_ms) VALUES (?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET error = excluded.error,
		since_ms = CASE WHEN links.status = excluded.status THEN links.since_ms ELSE excluded.since_ms END,
		status = excluded.status`, name, status, errText, time.Now().UnixMilli())
	return err
}

// SetLinkRemote records the hub at the other end of a link.
func (s *Store) SetLinkRemote(name, hubID, hubName string) error {
	_, err := s.db.Exec(`INSERT INTO links (name, remote_hub_id, remote_hub_name) VALUES (?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET remote_hub_id = excluded.remote_hub_id, remote_hub_name = excluded.remote_hub_name`,
		name, hubID, hubName)
	return err
}

// SetLinkWaiting records the last attention count from the remote hub.
func (s *Store) SetLinkWaiting(name string, n uint32) error {
	_, err := s.db.Exec(`INSERT INTO links (name, waiting) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET waiting = excluded.waiting`, name, n)
	return err
}
