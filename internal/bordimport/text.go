package bordimport

import (
	"errors"
	"fmt"
	"strings"
)

// Error is a failure the admin can act on. It names a line, a table or a
// column, never the data found there.
type Error struct {
	key  string
	args []any
	err  error
}

func newError(key string, args ...any) error { return &Error{key: key, args: args} }

func wrapError(err error, key string, args ...any) error {
	return &Error{key: key, args: args, err: err}
}

func (e *Error) Error() string { return e.Text("en") }
func (e *Error) Unwrap() error { return e.err }

// Text returns the message in Czech ("cs") or English.
func (e *Error) Text(lang string) string {
	args := make([]any, len(e.args))
	for i, a := range e.args {
		switch a := a.(type) {
		case []string:
			args[i] = list(a, lang)
		case []int64:
			args[i] = numbers(a, lang)
		default:
			args[i] = a
		}
	}
	s := tr(lang, "e."+e.key, args...)
	if e.err != nil {
		s += ": " + Message(e.err, lang)
	}
	return s
}

// Message returns err in the given language when it comes from this package.
func Message(err error, lang string) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Text(lang)
	}
	return err.Error()
}

func tr(lang, key string, args ...any) string {
	t, ok := texts[key]
	if !ok {
		return key
	}
	s := t[1]
	if lang == "cs" {
		s = t[0]
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}

// printable keeps control characters from an old name out of the terminal.
func printable(s string) string {
	return strings.Trim(fmt.Sprintf("%q", s), `"`)
}

var texts = map[string][2]string{
	"e.read":         {"Dump se nepodařilo přečíst", "Cannot read the dump"},
	"e.packed":       {"Dump je zabalený. Nejdřív ho rozbal na soubor .sql.", "The dump is compressed. Unpack it to a .sql file first."},
	"e.truncated":    {"Řádek %d: dump končí uprostřed, soubor není celý.", "Line %d: the dump ends early, the file is incomplete."},
	"e.unclosed":     {"Řádek %d: text, který tu začíná, nemá konec. Dump je useknutý nebo poškozený.", "Line %d: the text starting here never ends. The dump is cut off or damaged."},
	"e.not_sql":      {"Řádek %d: tohle není příkaz z SQL dumpu.", "Line %d: this is not a statement of an SQL dump."},
	"e.charset":      {"Řádek %d: dump není v UTF-8. Vyexportuj ho znovu s kódováním utf8mb4.", "Line %d: the dump is not in UTF-8. Export it again as utf8mb4."},
	"e.escapes":      {"Řádek %d: režim NO_BACKSLASH_ESCAPES import neumí. Vyexportuj dump bez něj.", "Line %d: the NO_BACKSLASH_ESCAPES mode is not supported. Export the dump without it."},
	"e.huge":         {"Řádek %d: jedna hodnota má přes 16 MB, dump je nejspíš poškozený.", "Line %d: a single value exceeds 16 MB, the dump is probably damaged."},
	"e.unsupported":  {"Řádek %d: tenhle tvar příkazu %s import neumí. Vyexportuj strukturu i data jako INSERT.", "Line %d: this form of %s is not supported. Export structure and data as INSERT."},
	"e.two_dbs":      {"Řádek %d: tabulka %s je v jiné databázi než ty předchozí, dump má víc databází. Vyexportuj jen databázi BORDu.", "Line %d: table %s is in another database than the previous ones, there is more than one database. Export only the BORD database."},
	"e.no_table":     {"V dumpu chybí tabulka %s. Je to dump BORDu a je celý?", "Table %s is missing from the dump. Is it a complete BORD dump?"},
	"e.no_structure": {"Řádek %d: u tabulky %s chybí názvy sloupců. Vyexportuj dump i se strukturou.", "Line %d: column names of table %s are unknown. Export the dump with its structure."},
	"e.no_column":    {"Řádek %d: tabulce %s chybí sloupec %s.", "Line %d: table %s has no column %s."},
	"e.row_length":   {"Řádek %d: záznam v tabulce %s má jiný počet hodnot než sloupců.", "Line %d: a record of table %s does not have one value per column."},
	"e.damaged":      {"Řádek %d: poškozený příkaz INSERT pro tabulku %s.", "Line %d: damaged INSERT for table %s."},
	"e.bad_value":    {"Řádek %d: nečitelná hodnota, tabulka %s, sloupec %s.", "Line %d: unreadable value, table %s, column %s."},
	"e.utf8":         {"Řádek %d: poškozený text (neplatné UTF-8), tabulka %s, sloupec %s.", "Line %d: damaged text (invalid UTF-8), table %s, column %s."},
	"e.duplicate":    {"Řádek %d: v tabulce %s je dvakrát číslo %d. Nejsou v souboru dva dumpy za sebou?", "Line %d: table %s has number %d twice. Does the file hold two dumps?"},

	"e.uploads":       {"Složku s přílohami nejde otevřít", "Cannot open the uploads folder"},
	"e.write":         {"Import se nepovedl a nic se nezapsalo", "The import failed and nothing was written"},
	"e.choice":        {"Volba pro „%s“: takový uživatel v dumpu není.", "Choice for “%s”: the dump has no such user."},
	"e.choice_twice":  {"Volba pro „%s“: vyber buď přejmenování, nebo propojení.", "Choice for “%s”: pick either rename or link."},
	"e.choice_empty":  {"Volba pro „%s“: nové jméno je prázdné.", "Choice for “%s”: the new name is empty."},
	"e.link":          {"Volba pro „%s“: účet „%s“ tu neexistuje.", "Choice for “%s”: there is no account “%s” here."},
	"e.name_conflict": {"Kolize jmen: %s. U každého vyber přejmenování, nebo propojení s účtem. Nic se nezapsalo.", "Name collisions: %s. Pick rename or link for each. Nothing was written."},
	"e.post_conflict": {"Čísla postů už tu patří jiným postům: %s. Importuj do instance, kde se ještě nepsalo. Nic se nezapsalo.", "Post numbers already belong to other posts here: %s. Import into an instance without posts. Nothing was written."},

	"category": {"Nezařazené", "Uncategorized"},

	"s.dry":        {"Zkouška nanečisto, nic se nezapsalo.", "Dry run, nothing was written."},
	"s.done":       {"Import hotový.", "Import finished."},
	"s.head":       {"celkem / nově / už dřív", "total / new / already here"},
	"s.categories": {"Kategorie", "Categories"},
	"s.boards":     {"Boardy", "Boards"},
	"s.users":      {"Uživatelé", "Users"},
	"s.threads":    {"Thready", "Threads"},
	"s.posts":      {"Posty včetně threadů", "Posts including threads"},
	"s.files":      {"Přílohy a profilovky", "Attachments and avatars"},
	"s.noend":      {"Dump nemá koncovou značku, takže nejde ověřit, že je celý. Zkontroluj počty.", "The dump has no end mark, so it may be incomplete. Check the counts."},
	"s.people":     {"Admini: %d, zabanovaní: %d, anonymní posty: %d", "Admins: %d, banned: %d, anonymous posts: %d"},
	"s.quotes":     {"Odkazy >>číslo: %d, z toho mrtvé: %d", ">>number quotes: %d, dead: %d"},
	"s.orphans":    {"Osiřelé posty (chybí thread nebo board), nepřenesou se: %s", "Orphaned posts (thread or board is gone), left out: %s"},
	"s.gone":       {"Odpovědi do threadů, které už tu někdo smazal, nepřenesou se: %s", "Replies to threads deleted here, left out: %s"},
	"s.nested":     {"Odpovědi na odpověď, zařazené do hlavního threadu: %s", "Replies to a reply, moved to the main thread: %s"},
	"s.unknown":    {"Posty smazaných uživatelů, budou anonymní: %s", "Posts of deleted users, become anonymous: %s"},
	"s.collisions": {"Kolize jmen, bez rozhodnutí import neproběhne: %s", "Name collisions, the import needs a decision: %s"},
	"s.postclash":  {"Čísla postů obsazená jinými posty, import neproběhne: %s", "Post numbers taken by other posts, the import will not run: %s"},
	"s.roles":      {"Uživatelé s neznámou rolí, budou obyčejní uživatelé: %s", "Users with an unknown role, become regular users: %s"},
	"s.names":      {"Jména, která by nová registrace nepustila (čísla uživatelů v BORDu): %s", "Names that a new registration would refuse (BORD user numbers): %s"},
	"s.slugs":      {"Upravené adresy boardů: %s", "Changed board addresses: %s"},
	"s.merged":     {"Boardy, které tu už jsou a posty se do nich přidají: %s", "Boards that exist here and will receive the posts: %s"},
	"s.nouploads":  {"Složka s přílohami nebyla zadaná, všechny se označí jako chybějící.", "No uploads folder was given, all files will be marked as missing."},
	"s.missing":    {"Chybějící přílohy: %s", "Missing files: %s"},
	"s.refused":    {"Odmítnuté přílohy (podivný název, symlink nebo jiný typ), označí se jako chybějící: %s", "Refused files (odd name, symlink or other type), marked as missing: %s"},
	"s.filled":     {"Dodatečně doplněné přílohy: %d", "Files filled in afterwards: %d"},
	"s.more":       {"a další (%d)", "and %d more"},
	"s.passwords":  {"Hesla ani e-maily se nepřenášejí. Každému pošli odkaz na nastavení hesla.", "Passwords and e-mails are not imported. Send everyone a link to set a password."},
}
