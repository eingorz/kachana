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

var people = []struct {
	name, bio string
	role      store.Role
	anon      bool
}{
	{"admin", "Platím server, takže mám pravdu.", store.RoleAdmin, false},
	{"moderka", "Mažu to, co není vtipné. Takže skoro všechno.", store.RoleMod, false},
	{"franta", "3x vyhozen z autoškoly", store.RoleUser, false},
	{"bara", "", store.RoleUser, false},
	{"rohlik42", ">být mnou\n>nemít bio", store.RoleUser, true},
	{"Žofie", "Jsem tu jenom kvůli receptům.", store.RoleUser, false},
}

// Accounts lists the sample accounts with their roles.
func Accounts() []string {
	var out []string
	for _, p := range people {
		out = append(out, fmt.Sprintf("%s (%s)", p.name, p.role))
	}
	return out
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

var threads = []thread{
	{"b", "", []post{
		{"franta", "kdo mi snědl řízek z lednice", "schnitzel"},
		{"?bara", ">>{0}\nnevim o čem mluvíš", ""},
		{"moderka", ">>{1}\n>nevim o čem mluvíš\npřesně tohle by řekl zloděj řízku", ""},
		{"?rohlik42", "byl suchej", ""},
		{"franta", ">>{3}\nTAKŽE TO BYL JSI TY", ""},
		{"?bara", ">>{4}\nto jsem nepsala já, já jsem číslo 1", ""},
	}},
	{"b", "Nakreslil jsem kachnu", []post{
		{"?rohlik42", "trvalo to 4 hodiny, buďte hodní", "duck"},
		{"Žofie", ">>{0}\nmá nohy na špatném konci", ""},
		{"admin", "Dávám to do hlavičky. :kachna:", ""},
		{"?rohlik42", ">>{2}\nděkuju, konečně uznání", ""},
		{"?franta", ">4 hodiny", ""},
	}},
	{"b", "sraz v pátek", []post{
		{"bara", "V sedm u nádraží. Kdo přijde pozdě, platí první rundu.", "clock"},
		{"franta", "přijdu v 8", ""},
		{"moderka", ">>{1}\nděkujeme za rundu", ""},
		{"Žofie", "Já můžu až v půl osmé, počítá se to?", ""},
		{"bara", ">>{3}\nPočítá.", ""},
	}},
	{"b", "", []post{
		{"?Žofie", ">být mnou\n>jít do obchodu pro mlíko\n>vrátit se s vrtačkou\n>pořád nemít mlíko", "milk"},
		{"franta", ">>{0}\njakou vrtačku", ""},
		{"?Žofie", ">>{1}\nmodrou", "drill"},
	}},
	{"hry", "Co hrajete", []post{
		{"rohlik42", "Hledám něco na večer pro čtyři lidi. Nesmí to vyžadovat myšlení.", "game"},
		{"franta", "karty", ""},
		{"?moderka", ">Nesmí to vyžadovat myšlení\ntakže @franta může taky", ""},
		{"franta", ">>{2}\nvidím tě", ""},
	}},
	{"hry", "Turnaj v piškvorkách, výsledky", []post{
		{"admin", "1. Žofie\n2. bara\n3. franta (diskvalifikován, kreslil trojúhelníky)", "grid"},
		{"franta", "pravidla trojúhelník nezakazovala", ""},
	}},
	{"jidlo", "Bramboračka", []post{
		{"Žofie", "Brambory, mrkev, celer, houby, majoránka. Majoránky dvakrát tolik, než si myslíš.", "soup"},
		{"bara", "Dávám tam ještě česnek na konec.", ""},
		{"?franta", "a řízek", ""},
		{"Žofie", ">>{2}\nNe.", ""},
	}},
	{"jidlo", "", []post{
		{"franta", "dá se rýže uvařit v rychlovarné konvici, ptám se pro sebe", "kettle"},
		{"moderka", ">>{0}\nBan.", ""},
		{"?bara", "dá, ale konvice pak umí jenom rýži", ""},
	}},
	{"foto", "Západ slunce z balkonu", []post{
		{"bara", "Žádný filtr.", "sunset"},
		{"?rohlik42", "ten panelák vlevo to kazí", ""},
		{"bara", ">>{1}\nv tom paneláku bydlíš", ""},
	}},
	{"foto", "Hory", []post{
		{"Žofie", "Šest hodin nahoru, dvacet minut na zadku dolů.", "mountains"},
		{"admin", "Kolik kalhot to stálo?", ""},
		{"Žofie", ">>{1}\nJedny.", ""},
	}},
}

// Old threads that push the small board over its limit.
var old = []string{
	"první post", "funguje to vůbec?", "test obrázku", "kdo je admin a proč já ne",
	"prosím přestaňte mazat moje posty o řízku",
}

// Fill expects an instance without users.
func Fill(ctx context.Context, st *store.Store) error {
	real := st.Now
	defer func() { st.Now = real }()
	rng := rand.New(rand.NewPCG(4, 2))
	clock := real().Add(-9 * 24 * time.Hour)
	st.Now = func() time.Time { return clock }

	settings, err := st.Settings(ctx)
	if err != nil {
		return err
	}
	settings.Rules = "1. Co se napíše tady, zůstane tady.\n2. Nadávat se smí, vyhrožovat ne.\n3. Řízek z lednice se nejí bez dovolení."
	// Marked first: a fill that was cut short must not look like real data.
	if err := st.MarkDemo(ctx); err != nil {
		return err
	}

	ids := map[string]int64{}
	hash := auth.HashPassword(Password)
	invite := ""
	for i, p := range people {
		var id int64
		if i == 0 {
			id, err = st.Setup(ctx, p.name, hash, settings)
			if err == nil {
				invite, err = st.NewInvite(ctx, id, time.Time{}, len(people)-1)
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
	for i, c := range []store.Category{
		{Name: "Obecné", Boards: []store.Board{
			{Slug: "b", Name: "Cokoliv", Description: "Všechno, co nepatří jinam. Takže všechno.", ThreadLimit: 4},
			{Slug: "foto", Name: "Fotky", ThreadLimit: 100}}},
		{Name: "Zájmy", Boards: []store.Board{
			{Slug: "hry", Name: "Hry", Description: "Počítačové, deskové i nervové", ThreadLimit: 100},
			{Slug: "jidlo", Name: "Jídlo", Description: "Recepty a varování", ThreadLimit: 100}}},
	} {
		c.Position = i
		if c.ID, err = st.SaveCategory(ctx, c); err != nil {
			return err
		}
		for j, b := range c.Boards {
			b.CategoryID, b.Position = c.ID, j
			if err := st.SaveBoard(ctx, b); err != nil {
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
	for i, body := range old {
		clock = clock.Add(5 * time.Hour)
		np := author([]string{"franta", "?bara", "rohlik42"}[i%3])
		np.Body = body
		if np.Image, err = egg(i); err != nil {
			return err
		}
		if _, err := st.CreateThread(ctx, boards["b"], "", np); err != nil {
			return err
		}
	}

	// Threads run side by side, so the boards look lived in.
	numbers := make([][]string, len(threads))
	left := 0
	for _, t := range threads {
		left += len(t.posts)
	}
	step := real().Add(-4*time.Minute).Sub(clock) / time.Duration(left)
	for left > 0 {
		i := rng.IntN(len(threads))
		t := threads[i]
		n := len(numbers[i])
		// Every thread exists before the first one is finished.
		if n == 0 && i > 0 && len(numbers[i-1]) == 0 || n == len(t.posts) || n == len(t.posts)-1 && len(numbers[len(threads)-1]) == 0 {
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
	return react(ctx, st, rng, ids, numbers)
}

// react lets people respond to about half of the posts.
func react(ctx context.Context, st *store.Store, rng *rand.Rand, ids map[string]int64, numbers [][]string) error {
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
