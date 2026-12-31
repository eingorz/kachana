package store

import (
	"context"

	"github.com/eingorz/kachana/internal/feed"
)

// Feed is the part of the store that decides the order of the doomscroll.
func (s *Store) Feed() feed.SQL { return feed.SQL{DB: s.db} }

// FeedPost is a post with what it needs to stand outside its thread.
type FeedPost struct {
	Post
	BoardSlug, BoardName, Subject string
	Closed                        bool
	Replies                       int // in the thread
}

// FeedPosts loads posts in the given order. Those deleted meanwhile are left out.
func (s *Store) FeedPosts(ctx context.Context, items []feed.Item) ([]FeedPost, error) {
	if len(items) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.Post
	}
	list, args := inList(ids)
	posts, err := s.posts(ctx, "WHERE p.deleted = 0 AND p.id IN "+list, args...)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT t.id, b.slug, b.name, t.subject, t.locked OR t.archived_at IS NOT NULL,
		(SELECT count(*) - 1 FROM posts x WHERE x.thread_id = t.id)
		FROM posts p JOIN threads t ON t.id = p.thread_id JOIN boards b ON b.id = t.board_id WHERE p.id IN `+list, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	threads := map[int64]FeedPost{}
	for rows.Next() {
		var id int64
		var f FeedPost
		if err := rows.Scan(&id, &f.BoardSlug, &f.BoardName, &f.Subject, &f.Closed, &f.Replies); err != nil {
			return nil, err
		}
		threads[id] = f
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	found := map[int64]FeedPost{}
	for _, p := range posts {
		if f, ok := threads[p.ThreadID]; ok {
			f.Post = p
			found[p.ID] = f
		}
	}
	var out []FeedPost
	for _, id := range ids {
		if f, ok := found[id]; ok {
			out = append(out, f)
		}
	}
	return out, nil
}
