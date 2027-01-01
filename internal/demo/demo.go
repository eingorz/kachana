// Package demo fills an empty instance with made-up people and posts.
package demo

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/store"
)

// Password is shared by all sample accounts.
const Password = "kachna123"

type person struct {
	name, bio string
	role      store.Role
	anon      bool // by default
}

type post struct {
	who  string // a leading ? means anonymously
	body string // {n} is the number of the n-th post in the thread, from 0
	pic  string
}

type thread struct {
	board, subject string
	posts          []post
}

// sample is everything that is written in one language. The people are in the
// same order in each: the admin, a moderator and the others.
type sample struct {
	anonName, rules string
	people          []person
	boards          []store.Category
	threads         []thread
	old             []string // threads that push the small board over its limit
	report          string   // why somebody reported a post
}

func in(lang string) *sample {
	if lang == "cs" {
		return &czech
	}
	return &english
}

// Accounts lists the sample accounts with their roles.
func Accounts(lang string) []string {
	var out []string
	for _, p := range in(lang).people {
		out = append(out, fmt.Sprintf("%s (%s)", p.name, p.role))
	}
	return out
}

// Fill expects an instance without users. lang is the language of everything in
// it: cs, or en for any other.
func Fill(ctx context.Context, st *store.Store, lang string) error {
	data := in(lang)
	real := st.Now
	defer func() { st.Now = real }()
	rng := rand.New(rand.NewPCG(4, 2))
	clock := real().Add(-9 * 24 * time.Hour)
	st.Now = func() time.Time { return clock }

	settings, err := st.Settings(ctx)
	if err != nil {
		return err
	}
	settings.AnonName, settings.Rules = data.anonName, data.rules
	if settings.Lang = "en"; lang == "cs" {
		settings.Lang = lang
	}
	// Marked first: a fill that was cut short must not look like real data.
	if err := st.MarkDemo(ctx); err != nil {
		return err
	}

	ids := map[string]int64{}
	hash := auth.HashPassword(Password)
	invite := ""
	for i, p := range data.people {
		var id int64
		if i == 0 {
			id, err = st.Setup(ctx, p.name, hash, settings)
			if err == nil {
				invite, err = st.NewInvite(ctx, id, time.Time{}, len(data.people)-1)
			}
		} else {
			id, err = st.Register(ctx, invite, p.name, hash)
		}
		if err != nil {
			return err
		}
		ids[p.name] = id
		if p.role != store.RoleUser {
			if err := st.SetRole(ctx, id, p.role); err != nil {
				return err
			}
		}
		if err := st.SaveProfile(ctx, id, store.Profile{Bio: p.bio, PostAnon: p.anon}); err != nil {
			return err
		}
		if i != 3 {
			im, err := avatar(i)
			if err != nil {
				return err
			}
			if err := st.SetAvatar(ctx, id, im); err != nil {
				return err
			}
		}
		clock = clock.Add(7 * time.Minute)
	}

	boards := map[string]int64{}
	for i, c := range data.boards {
		c.Position = i
		if c.ID, err = st.SaveCategory(ctx, c); err != nil {
			return err
		}
		for j, b := range c.Boards {
			b.CategoryID, b.Position = c.ID, j
			if _, err := st.SaveBoard(ctx, b); err != nil {
				return err
			}
			saved, err := st.Board(ctx, b.Slug)
			if err != nil {
				return err
			}
			boards[b.Slug] = saved.ID
		}
	}

	author := func(who string) store.NewPost {
		name, anon := strings.CutPrefix(who, "?")
		return store.NewPost{UserID: ids[name], Anon: anon}
	}
	for i, body := range data.old {
		clock = clock.Add(5 * time.Hour)
		np := author([]string{data.people[2].name, "?" + data.people[3].name, data.people[4].name}[i%3])
		np.Body = body
		if np.Image, err = egg(i); err != nil {
			return err
		}
		if _, err := st.CreateThread(ctx, boards["b"], "", np); err != nil {
			return err
		}
	}

	// Threads run side by side, so the boards look lived in.
	numbers := make([][]string, len(data.threads))
	left := 0
	for _, t := range data.threads {
		left += len(t.posts)
	}
	step := real().Add(-4*time.Minute).Sub(clock) / time.Duration(left)
	for left > 0 {
		i := rng.IntN(len(data.threads))
		t := data.threads[i]
		n := len(numbers[i])
		// Every thread exists before the first one is finished.
		if n == 0 && i > 0 && len(numbers[i-1]) == 0 || n == len(t.posts) || n == len(t.posts)-1 && len(numbers[len(data.threads)-1]) == 0 {
			continue
		}
		clock = clock.Add(step)
		p := t.posts[n]
		np := author(p.who)
		np.Body = p.body
		for k, num := range numbers[i] {
			np.Body = strings.ReplaceAll(np.Body, fmt.Sprintf("{%d}", k), num)
		}
		if p.pic != "" {
			if np.Image, err = picture(p.pic); err != nil {
				return err
			}
		}
		var id int64
		if n == 0 {
			id, err = st.CreateThread(ctx, boards[t.board], t.subject, np)
		} else {
			var thread int64
			fmt.Sscan(numbers[i][0], &thread)
			id, err = st.CreateReply(ctx, thread, np)
		}
		if err != nil {
			return fmt.Errorf("thread %d post %d: %w", i, n, err)
		}
		numbers[i] = append(numbers[i], fmt.Sprint(id))
		left--
	}
	if err := react(ctx, st, rng, data.people, ids, numbers); err != nil {
		return err
	}
	// The third post of the thread about tonight's game.
	var bad int64
	fmt.Sscan(numbers[4][2], &bad)
	return st.Report(ctx, bad, ids[data.people[2].name], data.report)
}

// react lets people respond to about half of the posts.
func react(ctx context.Context, st *store.Store, rng *rand.Rand, people []person, ids map[string]int64, numbers [][]string) error {
	all, err := st.Reactions(ctx)
	if err != nil {
		return err
	}
	for _, posts := range numbers {
		for _, n := range posts {
			for _, p := range people {
				if len(all) == 0 || rng.IntN(5) > 0 {
					continue
				}
				var post int64
				fmt.Sscan(n, &post)
				if err := st.React(ctx, post, ids[p.name], all[rng.IntN(len(all))].ID, true); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
