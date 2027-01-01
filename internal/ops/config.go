package ops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Installation is what install.sh left behind; all empty when it was not used.
type Installation struct{ Data, Service string }

// Installed finds the server that commands without --data mean.
func Installed() (Installation, error) {
	m, err := readInstall(InstallFile)
	return Installation{m["data"], m["service"]}, err
}

// ConfigText returns the config file, "" when there is none.
func ConfigText(l Layout) (string, error) {
	l, err := l.normal()
	if err != nil {
		return "", err
	}
	r, err := os.OpenRoot(filepath.Dir(l.Config))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer r.Close()
	b, err := readSmall(r, filepath.Base(l.Config))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// Setting is one line of the config file.
type Setting struct{ Key, Value string }

// EditConfig changes the given keys, drops the lines of one and keeps every
// other line as it is.
func EditConfig(text string, set []Setting, drop string) string {
	var out strings.Builder
	done := map[string]bool{}
	value := func(key string) (string, bool) {
		for _, s := range set {
			if s.Key == key {
				return s.Value, true
			}
		}
		return "", false
	}
	for line := range strings.Lines(text) {
		k, _, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if ok && k == drop {
			continue
		}
		v, change := value(k)
		if !ok || !change || strings.HasPrefix(k, "#") {
			out.WriteString(strings.TrimSuffix(line, "\n") + "\n")
			continue
		}
		if !done[k] { // a repeated key would win over the new value
			out.WriteString(k + " = " + v + "\n")
			done[k] = true
		}
	}
	for _, s := range set {
		if !done[s.Key] {
			out.WriteString(s.Key + " = " + s.Value + "\n")
			done[s.Key] = true
		}
	}
	return out.String()
}

// WriteConfig replaces the config file in one step. The new file belongs to
// the owner of the data, also when root runs the command.
func WriteConfig(l Layout, text string) error {
	s, err := openSite(l, true)
	if err != nil {
		return err
	}
	defer s.Close()
	tmp, err := s.tmp(s.conf)
	if err != nil {
		return err
	}
	defer tmp.Close()
	f, err := tmp.OpenFile(configName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if err := errors.Join(err, f.Sync(), f.Close(), s.chown(tmp.Root, configName)); err != nil {
		return err
	}
	return s.conf.Rename(filepath.Join(tmp.name, configName), filepath.Base(s.Config))
}
