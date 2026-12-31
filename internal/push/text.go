package push

// Texts are kept here so the package stands on its own.
var texts = map[string]map[string]string{
	"cs": {
		"title.reply":      "nová odpověď",
		"title.mention":    "zmínka",
		"title.thread":     "nový thread",
		"title.test":       "zkouška",
		"title.fallback":   "Něco nového",
		"test.body":        "Notifikace na tomhle zařízení fungují.",
		"attachment":       "(příloha)",
		"offline.title":    "Jsi offline",
		"offline.body":     "Bez připojení se nic nového nenačte.",
		"offline.retry":    "Zkusit znovu",
		"head":             "Notifikace",
		"enable":           "Zapnout na tomhle zařízení",
		"disable":          "Vypnout na tomhle zařízení",
		"test":             "Poslat zkušební",
		"state.on":         "Na tomhle zařízení jsou zapnuté.",
		"state.off":        "Na tomhle zařízení jsou vypnuté.",
		"state.sent":       "Odesláno. Má přijít během pár sekund.",
		"state.denied":     "Prohlížeč má notifikace pro tenhle web zakázané. Povol je v nastavení prohlížeče a načti stránku znovu.",
		"state.error":      "Nepovedlo se to. Zkus to za chvíli znovu.",
		"state.nopush":     "Tenhle prohlížeč notifikace neumí, nebo web neběží přes HTTPS.",
		"state.ioshome":    "Na iPhonu a iPadu fungují notifikace až z ikony na ploše:",
		"state.iosversion": "Notifikace potřebují iOS nebo iPadOS 16.4 a novější. Aktualizuj zařízení.",
		"ios.1":            "Klepni na Sdílet a vyber Přidat na plochu.",
		"ios.2":            "Otevři appku z nové ikony a znovu se přihlas.",
		"ios.3":            "Vrať se sem do nastavení a notifikace zapni.",
		"noscript":         "Zapnutí notifikací potřebuje JavaScript.",
		"pref.head":        "Upozornit na",
		"pref.reply":       "odpovědi na moje posty",
		"pref.mention":     "zmínky (@jméno)",
		"pref.thread":      "nové thready",
		"save":             "Uložit",
	},
	"en": {
		"title.reply":      "new reply",
		"title.mention":    "mention",
		"title.thread":     "new thread",
		"title.test":       "test",
		"title.fallback":   "Something new",
		"test.body":        "Notifications work on this device.",
		"attachment":       "(attachment)",
		"offline.title":    "You are offline",
		"offline.body":     "Nothing new will load without a connection.",
		"offline.retry":    "Try again",
		"head":             "Notifications",
		"enable":           "Turn on for this device",
		"disable":          "Turn off for this device",
		"test":             "Send a test",
		"state.on":         "They are on for this device.",
		"state.off":        "They are off for this device.",
		"state.sent":       "Sent. It should arrive in a few seconds.",
		"state.denied":     "The browser blocks notifications for this site. Allow them in the browser settings and reload the page.",
		"state.error":      "That did not work. Try again in a while.",
		"state.nopush":     "This browser does not support notifications, or the site does not use HTTPS.",
		"state.ioshome":    "On iPhone and iPad, notifications only work from the Home Screen icon:",
		"state.iosversion": "Notifications need iOS or iPadOS 16.4 or newer. Update the device.",
		"ios.1":            "Tap Share and choose Add to Home Screen.",
		"ios.2":            "Open the app from the new icon and log in again.",
		"ios.3":            "Come back here to the settings and turn notifications on.",
		"noscript":         "Turning on notifications needs JavaScript.",
		"pref.head":        "Notify me about",
		"pref.reply":       "replies to my posts",
		"pref.mention":     "mentions (@name)",
		"pref.thread":      "new threads",
		"save":             "Save",
	},
}

// text returns a text in lang, or in Czech for an unknown language.
func text(lang, key string) string {
	if m, ok := texts[lang]; ok {
		return m[key]
	}
	return texts["cs"][key]
}
