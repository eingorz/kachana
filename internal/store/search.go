package store

import (
	"context"
	"database/sql/driver"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/eingorz/kachana/internal/fold"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("fold", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		s, _ := args[0].(string)
		return fold.String(s), nil
	})
}

// allWords is a condition that column contains every one of the folded words.
func allWords(column string, words []string) (string, []any) {
	var args []any
	for _, w := range words {
		args = append(args, w)
	}
	return strings.TrimSuffix(strings.Repeat("instr(fold("+column+"), ?) > 0 AND ", len(words)), " AND "), args
}

// SearchThreads looks for folded words in subjects and first posts. Authors
// are left out on purpose: finding a post by its author would give away who
// wrote the anonymous ones.
func (s *Store) SearchThreads(ctx context.Context, words []string, limit int) ([]Thread, error) {
	if len(words) == 0 {
		return nil, nil
	}
	both, args := allWords("t.subject || ' ' || p.body", words)
	title, more := allWords("t.subject", words)
	args = append(append(args, more...), limit)
	return s.threads(ctx, "WHERE p.deleted = 0 AND "+both+" ORDER BY "+title+" DESC, t.bumped_at DESC, t.id DESC LIMIT ?", args...)
}

// SearchPosts looks for folded words in replies, newest first. As in
// SearchThreads, authors do not count.
func (s *Store) SearchPosts(ctx context.Context, words []string, limit int) ([]Post, error) {
	if len(words) == 0 {
		return nil, nil
	}
	cond, args := allWords("p.body", words)
	return s.posts(ctx, "WHERE p.id <> p.thread_id AND p.deleted = 0 AND "+cond+" ORDER BY p.id DESC LIMIT ?", append(args, limit)...)
}

// BoardActivity counts posts by board since a moment.
func (s *Store) BoardActivity(ctx context.Context, since time.Time) (map[int64]int, error) {
	out := map[int64]int{}
	err := s.pairs(ctx, func(board, n int64) { out[board] = int(n) },
		"SELECT t.board_id, count(*) FROM posts p JOIN threads t ON t.id = p.thread_id WHERE p.created_at >= ? GROUP BY t.board_id", since.Unix())
	return out, err
}
