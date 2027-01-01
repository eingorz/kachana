package demo

import "github.com/eingorz/kachana/internal/store"

var english = sample{
	anonName: "Anonymous duck",
	rules:    "1. What is written here stays here.\n2. Swearing is fine, threats are not.\n3. Nobody eats a schnitzel from the fridge without asking.",
	people: []person{
		{"admin", "I pay for the server, so I am right.", store.RoleAdmin, false},
		{"maud", "I delete what is not funny. So nearly everything.", store.RoleMod, false},
		{"frank", "thrown out of driving school 3 times", store.RoleUser, false},
		{"bea", "", store.RoleUser, false},
		{"toast42", ">be me\n>have no bio", store.RoleUser, true},
		{"Zoe", "I am only here for the recipes.", store.RoleUser, false},
	},
	boards: []store.Category{
		{Name: "Everyday", Boards: []store.Board{
			{Slug: "b", Name: "Anything", Description: "Whatever does not fit elsewhere. So everything.", ThreadLimit: 8},
			{Slug: "photos", Name: "Photos", ThreadLimit: 100}}},
		{Name: "Hobbies", Boards: []store.Board{
			{Slug: "games", Name: "Games", Description: "On a screen, on a table and on your nerves", ThreadLimit: 100},
			{Slug: "food", Name: "Food", Description: "Recipes and warnings", ThreadLimit: 100}}},
	},
	threads: []thread{
		{"b", "", []post{
			{"frank", "who ate my schnitzel from the fridge", "schnitzel"},
			{"?bea", ">>{0}\nno idea what you mean", ""},
			{"maud", ">>{1}\n>no idea what you mean\nexactly what a schnitzel thief would say", ""},
			{"Zoe", "Only the mustard is left. That is no coincidence.", "fridge"},
			{"?toast42", "it was dry", ""},
			{"frank", ">>{4}\nSO IT WAS YOU", ""},
			{"?bea", ">>{5}\nthat was not me, I am number 1", ""},
		}},
		{"b", "I drew a duck", []post{
			{"?toast42", "took me 4 hours, be nice", "duck"},
			{"Zoe", ">>{0}\nthe legs are on the wrong end", ""},
			{"admin", "This goes into the header. :kachna:", ""},
			{"?toast42", ">>{2}\nthank you, recognition at last", ""},
			{"?frank", ">4 hours", ""},
		}},
		{"b", "Friday meetup", []post{
			{"bea", "Seven at the station. Whoever is late pays for the first round.", "clock"},
			{"frank", "I will be there at 8", ""},
			{"maud", ">>{1}\nthank you for the round", ""},
			{"Zoe", "I cannot make it before half past seven, does that count?", ""},
			{"bea", ">>{3}\nIt counts.", ""},
		}},
		{"b", "", []post{
			{"?Zoe", ">be me\n>go to the shop for milk\n>come back with a drill\n>still have no milk", "milk"},
			{"frank", ">>{0}\nwhat kind of drill", ""},
			{"?Zoe", ">>{1}\na blue one", "drill"},
		}},
		{"games", "What are you playing", []post{
			{"toast42", "Looking for something for four people tonight. It must not require thinking.", "game"},
			{"frank", "cards", ""},
			{"?maud", ">It must not require thinking\nso @frank can join", ""},
			{"frank", ">>{2}\nI can see you", ""},
		}},
		{"games", "Noughts and crosses, the results", []post{
			{"admin", "1. Zoe\n2. bea\n3. frank (disqualified, he drew triangles)", "grid"},
			{"frank", "the rules did not forbid a triangle", ""},
		}},
		{"food", "Potato soup", []post{
			{"Zoe", "Potatoes, carrots, celery root, mushrooms, marjoram. Twice as much marjoram as you think.", "soup"},
			{"bea", "I add garlic at the end.", ""},
			{"?frank", "and a schnitzel", ""},
			{"Zoe", ">>{2}\nNo.", ""},
		}},
		{"food", "", []post{
			{"frank", "can you cook rice in a kettle, asking for myself", "kettle"},
			{"maud", ">>{0}\nBanned.", ""},
			{"?bea", "you can, but after that the kettle only makes rice", ""},
		}},
		{"photos", "Sunset from my balcony", []post{
			{"bea", "No filter.", "sunset"},
			{"?toast42", "the tower block on the left ruins it", ""},
			{"bea", ">>{1}\nyou live in that block", ""},
		}},
		{"photos", "Mountains", []post{
			{"Zoe", "Six hours up, twenty minutes down on my backside.", "mountains"},
			{"admin", "How many trousers did it cost?", ""},
			{"Zoe", ">>{1}\nOne pair.", ""},
		}},
		{"b", "He found the clean laundry", []post{
			{"Zoe", "Twenty minutes out of the dryer. I live here, he owns the place.", "cat"},
			{"bea", "that look says you are interrupting", ""},
			{"?frank", ">>{1}\nthat look says it is Tuesday", ""},
			{"Zoe", "Washing it all again. He is choosing what comes next.", ""},
		}},
		{"b", "The server lives", []post{
			{"admin", "New disks are in. Everything is backed up twice because of what happened in March.", "server"},
			{"toast42", "what happened in March", ""},
			{"admin", ">>{1}\nWe do not talk about it.", ""},
			{"?maud", "coffee. coffee happened.", ""},
		}},
		{"b", "survived my holiday", []post{
			{"toast42", "3 weeks without water, looks better than me", "cactus"},
			{"Zoe", "It is a cactus. It likes it that way.", ""},
			{"toast42", ">>{1}\nI respect it", ""},
		}},
		{"b", "Pizza at 3 am", []post{
			{"bea", "No regrets. The pineapple was the cook's mistake, not mine.", "pizza"},
			{"frank", "pineapple is not a mistake, pineapple is a decision", ""},
		}},
	},
	old: []string{
		"first post", "does this even work?", "testing a picture", "who is the admin and why not me",
		"please stop deleting my posts about schnitzel",
	},
	report: "It insults me. It is true, but it insults me.",
}
