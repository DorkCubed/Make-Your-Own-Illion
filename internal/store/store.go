// Package store keeps every guess in SQLite. It enforces the guess limit
// server-side and provides the answer counts the player-data toggle uses.
package store

import (
	"context"
	"database/sql"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no cgo needed
)

// Store is a guess log.
type Store struct{ db *sql.DB }

// Guess is one submitted answer.
type Guess struct {
	Player    string
	Day       string
	Question  string
	Input     string
	Outcome   string // match | wrong | nomatch | timeout
	Answer    string // valid answer id, "" unless outcome is match
	Display   string // what to show: the canonical answer, or the input
	Tier      string
	Points    int
	Corrected bool
	Created   time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS guesses (
	id         INTEGER PRIMARY KEY,
	player     TEXT    NOT NULL,
	day        TEXT    NOT NULL,
	question   TEXT    NOT NULL,
	input      TEXT    NOT NULL,
	outcome    TEXT    NOT NULL,
	answer     TEXT    NOT NULL DEFAULT '',
	display    TEXT    NOT NULL DEFAULT '',
	tier       TEXT    NOT NULL DEFAULT '',
	points     INTEGER NOT NULL DEFAULT 0,
	corrected  INTEGER NOT NULL DEFAULT 0,
	created_at TEXT    NOT NULL
);
CREATE INDEX IF NOT EXISTS guesses_by_question ON guesses(day, question, answer);
CREATE INDEX IF NOT EXISTS guesses_by_player   ON guesses(player, day);
`

// Open opens (or creates) a database. Use ":memory:" for tests.
func Open(path string) (*Store, error) {
	dsn := path
	if path != ":memory:" {
		dsn = "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite has one writer; keep it simple and safe
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Add records a guess.
func (s *Store) Add(ctx context.Context, g Guess) error {
	if g.Created.IsZero() {
		g.Created = time.Now()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO guesses (player, day, question, input, outcome, answer, display, tier, points, corrected, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.Player, g.Day, g.Question, g.Input, g.Outcome, g.Answer, g.Display, g.Tier, g.Points, g.Corrected,
		g.Created.UTC().Format(time.RFC3339))
	return err
}

// PlayerDay returns a player's guesses for a day, oldest first.
func (s *Store) PlayerDay(ctx context.Context, player, day string) ([]Guess, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT question, input, outcome, answer, display, tier, points, corrected, created_at
		 FROM guesses WHERE player = ? AND day = ? ORDER BY id`, player, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Guess
	for rows.Next() {
		g := Guess{Player: player, Day: day}
		var created string
		if err := rows.Scan(&g.Question, &g.Input, &g.Outcome, &g.Answer, &g.Display, &g.Tier, &g.Points, &g.Corrected, &created); err != nil {
			return nil, err
		}
		g.Created, _ = time.Parse(time.RFC3339, created)
		out = append(out, g)
	}
	return out, rows.Err()
}

// Counts returns how many players gave each valid answer to a question, and
// the total number of valid guesses.
func (s *Store) Counts(ctx context.Context, day, question string) (map[string]int, int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT answer, COUNT(DISTINCT player) FROM guesses
		 WHERE day = ? AND question = ? AND outcome = 'match' GROUP BY answer`, day, question)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	counts := map[string]int{}
	total := 0
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, 0, err
		}
		counts[id] = n
		total += n
	}
	return counts, total, rows.Err()
}

// Players counts the distinct players who answered a question at all.
func (s *Store) Players(ctx context.Context, day, question string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT player) FROM guesses WHERE day = ? AND question = ?`, day, question).Scan(&n)
	return n, err
}

// Miss is an input that didn't match any valid answer.
type Miss struct {
	Question string
	Input    string
	Count    int
}

// Misses lists the most common inputs that matched nothing - usually a
// missing alias or a valid answer you forgot.
func (s *Store) Misses(ctx context.Context, day string, limit int) ([]Miss, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT question, lower(trim(input)) AS i, COUNT(*) AS n FROM guesses
		 WHERE day = ? AND outcome = 'nomatch' AND trim(input) != ''
		 GROUP BY question, i ORDER BY n DESC, question, i LIMIT ?`, day, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Miss
	for rows.Next() {
		var m Miss
		if err := rows.Scan(&m.Question, &m.Input, &m.Count); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
