package ops

import (
	"fmt"
	"os"
	"strings"
)

// Error is a failure with a text for the user. Key selects the text.
type Error struct {
	Key  string
	Args []any
	Err  error
}

func (e *Error) Error() string { return e.Text("en") }

// Text explains the error in the given language.
func (e *Error) Text(lang string) string {
	s := text(lang, e.Key, e.Args...)
	if e.Err != nil {
		s += "\n" + explain(lang, e.Err)
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Key == e.Key
}

var (
	ErrBusy     = &Error{Key: "err.busy"}
	ErrRunning  = &Error{Key: "err.running"}
	ErrTooNew   = &Error{Key: "err.toonew"}
	ErrInsecure = &Error{Key: "err.insecure"}
)

// Lang picks the language of messages from the environment.
func Lang(getenv func(string) string) string {
	for _, k := range []string{"KACHANA_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.ToLower(getenv(k)); v != "" {
			if strings.HasPrefix(v, "cs") || strings.HasPrefix(v, "sk") {
				return "cs"
			}
			return "en"
		}
	}
	return "en"
}

func text(lang, key string, args ...any) string {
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

func explain(lang string, err error) string {
	if e, ok := err.(*Error); ok {
		return e.Text(lang)
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var parts []string
		for _, e := range j.Unwrap() {
			parts = append(parts, explain(lang, e))
		}
		return strings.Join(parts, "\n")
	}
	s := err.Error()
	if os.IsPermission(err) && os.Geteuid() != 0 {
		s += "\n" + text(lang, "err.sudo")
	}
	return s
}

// Czech, English.
var texts = map[string][2]string{
	"err.busy":         {"Nad těmito daty už běží jiná záloha, obnova nebo aktualizace.", "Another backup, restore or update is already working with this data."},
	"err.running":      {"Server běží mimo systemd. Nejdřív ho zastav a pak příkaz zopakuj.", "The server is running outside systemd. Stop it first, then repeat the command."},
	"err.toonew":       {"Zálohu vytvořila novější verze. Nejdřív aktualizuj Kachanu.", "The backup was made by a newer version. Update Kachana first."},
	"err.insecure":     {"Vydání se stahuje jen přes HTTPS. Pro vlastní server bez HTTPS přidej --allow-http.", "Releases are only downloaded over HTTPS. Add --allow-http for your own server without it."},
	"err.sudo":         {"Chybí oprávnění, zkus to se sudo.", "Permission denied, try again with sudo."},
	"err.nodata":       {"V %s není žádná databáze Kachany. Jinou složku zadáš přes --data.", "There is no Kachana database in %s. Choose another directory with --data."},
	"err.link":         {"%s má být skutečný soubor nebo složka, ne odkaz jinam. Kvůli bezpečnosti nic nepokračuje. Zálohu jinam uložíš přes --output.", "%s has to be a real file or directory, not a link elsewhere. Stopped for safety. Use --output to store a backup somewhere else."},
	"err.db":           {"Databáze je poškozená:", "The database is damaged:"},
	"err.archive":      {"Záloha je poškozená nebo to není záloha Kachany. Současná data zůstala beze změny.", "The backup is damaged or is not a Kachana backup. The current data was not touched."},
	"err.confdata":     {"Konfigurace v záloze ukazuje na data v %s, ale obnovuje se do %s. Přidej --keep-config a současná konfigurace zůstane.", "The config in the backup points to data in %s, but the restore goes to %s. Add --keep-config to keep the current config."},
	"err.journal":      {"Přerušenou obnovu nejde vrátit, soubor %s je nečitelný. Původní data jsou ve složce before-restore-* vedle něj.", "An interrupted restore cannot be undone because %s is unreadable. The original data is in the before-restore-* directory next to it."},
	"err.health":       {"Server po startu neodpověděl na %s:", "The server did not answer on %s after the start:"},
	"err.restorestart": {"S obnovenými daty server nenaběhl. Vrátila se původní data.", "The server did not start with the restored data. The original data is back."},
	"err.oldstart":     {"Původní verzi se nepodařilo znovu spustit. Spusť ji ručně a podívej se do logu.", "The original version could not be started again. Start it by hand and check the log."},
	"err.release":      {"Vydání na adrese %s nejde použít:", "The release at %s cannot be used:"},
	"err.checksum":     {"Kontrolní součet souboru %s nesedí. Nic se nezměnilo.", "The checksum of %s does not match. Nothing was changed."},
	"err.binary":       {"Stažená verze na tomhle stroji nejde spustit. Nic se nezměnilo.", "The downloaded version does not run on this machine. Nothing was changed."},
	"err.update":       {"Nová verze nenaběhla. Vrátila se verze %s i data z doby před aktualizací.", "The new version did not start. Version %s and the data from before the update are back."},
	"err.rollback":     {"Nová verze nenaběhla a návrat se nepovedl. Předchozí binárka: %s, záloha dat: %s.", "The new version did not start and the rollback failed. Previous binary: %s, data backup: %s."},
	"err.usage":        {"Neplatné použití: %s", "Invalid usage: %s"},

	"step.download": {"Stahuju verzi %s", "Downloading version %s"},
	"step.stop":     {"Zastavuju server", "Stopping the server"},
	"step.backup":   {"Zálohuju data", "Backing up the data"},
	"step.start":    {"Zkouším verzi %s", "Trying version %s"},
	"step.rollback": {"Nenaběhla, vracím verzi %s", "It did not start, going back to %s"},

	"ok.backup":     {"Záloha je hotová: %s (%s, souborů: %d)", "Backup finished: %s (%s, files: %d)"},
	"ok.skipped":    {"V záloze není: %s", "Not in the backup: %s"},
	"ok.verify":     {"Záloha je v pořádku: verze %s, vytvořena %s, souborů: %d", "The backup is fine: version %s, created %s, files: %d"},
	"ok.restore":    {"Data jsou obnovená ze zálohy z %s.", "The data was restored from the backup made on %s."},
	"ok.aside":      {"Původní data zůstala v %s. Až je nebudeš potřebovat, smaž je.", "The previous data was kept in %s. Delete it when you no longer need it."},
	"ok.update":     {"Aktualizováno z %s na %s. Záloha z doby před tím: %s", "Updated from %s to %s. Backup from before: %s"},
	"ok.start":      {"Server teď neběží, spusť ho.", "The server is not running now, start it."},
	"ok.current":    {"Verze %s je aktuální.", "Version %s is up to date."},
	"ok.available":  {"K dispozici je verze %s, běží %s.", "Version %s is available, this is %s."},
	"help.backup":   {"kachana backup [--output SOUBOR]\n  Uloží databázi, soubory a konfiguraci do jednoho archivu. Server může běžet.", "kachana backup [--output FILE]\n  Saves the database, uploads and config into one archive. The server may keep running."},
	"help.verify":   {"kachana verify SOUBOR\n  Zkontroluje zálohu a nic nezmění.", "kachana verify FILE\n  Checks a backup and changes nothing."},
	"help.restore":  {"kachana restore [--keep-config] SOUBOR\n  Vrátí data ze zálohy. Současná data odloží stranou.", "kachana restore [--keep-config] FILE\n  Brings data back from a backup. The current data is kept aside."},
	"help.update":   {"kachana update [--check] [--force] [--release-url URL] [--allow-http]\n  Stáhne novou verzi, zálohuje data a při neúspěchu vrátí původní stav.", "kachana update [--check] [--force] [--release-url URL] [--allow-http]\n  Downloads a new version, backs up the data and goes back if it fails."},
	"help.common":   {"Volby piš před jméno souboru. Datovou složku určuje --data.", "Put options before the file name. --data selects the data directory."},
	"usage.file":    {"je potřeba právě jeden soubor", "exactly one file is needed"},
	"usage.extra":   {"přebývá %s", "unexpected %s"},
	"usage.missing": {"%s potřebuje hodnotu", "%s needs a value"},
}
