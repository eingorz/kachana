package demo

import "github.com/eingorz/kachana/internal/store"

var czech = sample{
	anonName: "Anonymní kachna",
	rules:    "1. Co se napíše tady, zůstane tady.\n2. Nadávat se smí, vyhrožovat ne.\n3. Řízek z lednice se nejí bez dovolení.",
	people: []person{
		{"admin", "Platím server, takže mám pravdu.", store.RoleAdmin, false},
		{"moderka", "Mažu to, co není vtipné. Takže skoro všechno.", store.RoleMod, false},
		{"franta", "3x vyhozen z autoškoly", store.RoleUser, false},
		{"bara", "", store.RoleUser, false},
		{"rohlik42", ">být mnou\n>nemít bio", store.RoleUser, true},
		{"Žofie", "Jsem tu jenom kvůli receptům.", store.RoleUser, false},
	},
	boards: []store.Category{
		{Name: "Obecné", Boards: []store.Board{
			{Slug: "b", Name: "Cokoliv", Description: "Všechno, co nepatří jinam. Takže všechno.", ThreadLimit: 8},
			{Slug: "foto", Name: "Fotky", ThreadLimit: 100}}},
		{Name: "Zájmy", Boards: []store.Board{
			{Slug: "hry", Name: "Hry", Description: "Počítačové, deskové i nervové", ThreadLimit: 100},
			{Slug: "jidlo", Name: "Jídlo", Description: "Recepty a varování", ThreadLimit: 100}}},
	},
	threads: []thread{
		{"b", "", []post{
			{"franta", "kdo mi snědl řízek z lednice", "schnitzel"},
			{"?bara", ">>{0}\nnevim o čem mluvíš", ""},
			{"moderka", ">>{1}\n>nevim o čem mluvíš\npřesně tohle by řekl zloděj řízku", ""},
			{"Žofie", "V lednici zbyla jen hořčice. To není náhoda.", "fridge"},
			{"?rohlik42", "byl suchej", ""},
			{"franta", ">>{4}\nTAKŽE TO BYL JSI TY", ""},
			{"?bara", ">>{5}\nto jsem nepsala já, já jsem číslo 1", ""},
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
		{"b", "Obsadil čisté prádlo", []post{
			{"Žofie", "Dvacet minut po praní. Já tu bydlím, jemu to patří.", "cat"},
			{"bara", "ten pohled říká, že rušíš", ""},
			{"?franta", ">>{1}\nten pohled říká, že je úterý", ""},
			{"Žofie", "Prádlo peru znovu. On si vybírá, co bude příště.", ""},
		}},
		{"b", "Server žije", []post{
			{"admin", "Nové disky jsou uvnitř. Všechno je zálohované dvakrát, kvůli tomu, co se stalo v březnu.", "server"},
			{"rohlik42", "co se stalo v březnu", ""},
			{"admin", ">>{1}\nO tom nemluvíme.", ""},
			{"?moderka", "káva. stala se káva.", ""},
		}},
		{"b", "přežil dovolenou", []post{
			{"rohlik42", "3 týdny bez vody, vypadá líp než já", "cactus"},
			{"Žofie", "To je kaktus. On to takhle chce.", ""},
			{"rohlik42", ">>{1}\nrespektuju ho", ""},
		}},
		{"b", "Pizza ve tři ráno", []post{
			{"bara", "Žádné výčitky. Ananas byl omyl kuchaře, ne můj.", "pizza"},
			{"franta", "ananas není omyl, ananas je rozhodnutí", ""},
		}},
	},
	old: []string{
		"první post", "funguje to vůbec?", "test obrázku", "kdo je admin a proč já ne",
		"prosím přestaňte mazat moje posty o řízku",
	},
	report: "Uráží mě to. Je to pravda, ale uráží.",
}
