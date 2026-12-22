package main

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"path/filepath"
	"time"

	"go.etcd.io/bbolt"
	_ "modernc.org/sqlite"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/storage/daylog"
)

type daylogEngine struct{ store *history.Store }

func openDaylog(dir string) (engine, error) { return daylogEngine{history.New(dir)}, nil }

func (e daylogEngine) append(node string, batch []model.Measurement) error {
	_, err := e.store.AppendMeasurements(context.Background(), node, batch)
	return err
}

func (e daylogEngine) scan(node string, from, to time.Time) (int, error) {
	page, err := e.store.Measurements(context.Background(), history.Filter{Nodes: []string{node}}, daylog.Range{From: from, To: to}, "", 1_000_000)
	return len(page.Measurements), err
}

func (daylogEngine) close() error { return nil }

type boltEngine struct{ db *bbolt.DB }

func openBolt(dir string) (engine, error) {
	db, err := bbolt.Open(filepath.Join(dir, "data.db"), 0o600, nil)
	return boltEngine{db}, err
}

func boltKey(at time.Time, id string) []byte {
	return append(binary.BigEndian.AppendUint64(nil, uint64(at.UnixNano())), id...)
}

func (e boltEngine) append(node string, batch []model.Measurement) error {
	return e.db.Update(func(tx *bbolt.Tx) error {
		bucket, err := tx.CreateBucketIfNotExists([]byte(node))
		if err != nil {
			return err
		}
		for _, m := range batch {
			data, err := json.Marshal(m)
			if err != nil {
				return err
			}
			if err := bucket.Put(boltKey(m.At, m.ID), data); err != nil {
				return err
			}
		}
		return nil
	})
}

func (e boltEngine) scan(node string, from, to time.Time) (n int, err error) {
	err = e.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte(node))
		if bucket == nil {
			return nil
		}
		end := string(boltKey(to, ""))
		cursor := bucket.Cursor()
		for k, v := cursor.Seek(boltKey(from, "")); k != nil && string(k) < end; k, v = cursor.Next() {
			var m model.Measurement
			if err := json.Unmarshal(v, &m); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

func (e boltEngine) close() error { return e.db.Close() }

type sqliteEngine struct{ db *sql.DB }

func openSQLite(dir string) (engine, error) {
	db, err := sql.Open("sqlite", filepath.Join(dir, "data.db")+"?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS measurement (
		node TEXT NOT NULL, at INTEGER NOT NULL, id TEXT NOT NULL, data BLOB NOT NULL,
		PRIMARY KEY (node, at, id)) WITHOUT ROWID`)
	return sqliteEngine{db}, err
}

func (e sqliteEngine) append(node string, batch []model.Measurement) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert, err := tx.Prepare(`INSERT OR IGNORE INTO measurement VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, m := range batch {
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := insert.Exec(node, m.At.UnixNano(), m.ID, data); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (e sqliteEngine) scan(node string, from, to time.Time) (n int, err error) {
	rows, err := e.db.Query(`SELECT data FROM measurement WHERE node = ? AND at >= ? AND at < ? ORDER BY at, id`, node, from.UnixNano(), to.UnixNano())
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var m model.Measurement
		if err := rows.Scan(&data); err != nil {
			return n, err
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

func (e sqliteEngine) close() error { return e.db.Close() }
