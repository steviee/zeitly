package reconcile

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Paket und Erweiterung für die Statusanzeige (Spec mehr-zeit 5, E5).
const (
	indicatorPackage  = "gnome-shell-extension-appindicator"
	indicatorMetadata = "usr/share/gnome-shell/extensions/appindicatorsupport@rgcjonas.gmail.com/metadata.json"
	packagesFile      = "var/lib/zeitly/packages.json"
)

// indicatorPart installiert die AppIndicator-Erweiterung. Entfernt wird sie
// nur, wenn zeitly sie selbst installiert hat. Eingeschaltet wird sie pro
// Sitzung vom Agenten (sys.EnsureIndicator), nicht hier.
type indicatorPart struct{}

func (indicatorPart) Name() string { return "appindicator" }

func (indicatorPart) Check(e Env) (bool, error) {
	_, err := os.Stat(e.Path(indicatorMetadata))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (indicatorPart) Apply(e Env) error {
	if err := e.Exec("pacman", "-S", "--noconfirm", "--needed", indicatorPackage); err != nil {
		return err
	}
	pk, err := loadPackages(e)
	if err != nil {
		return err
	}
	if !slices.Contains(pk.Installed, indicatorPackage) {
		pk.Installed = append(pk.Installed, indicatorPackage)
	}
	return pk.save(e)
}

func (indicatorPart) Remove(e Env) error {
	pk, err := loadPackages(e)
	if err != nil || !slices.Contains(pk.Installed, indicatorPackage) {
		return err
	}
	if _, err := os.Stat(e.Path(indicatorMetadata)); err == nil {
		if err := e.Exec("pacman", "-Rns", "--noconfirm", indicatorPackage); err != nil {
			return err
		}
	}
	pk.Installed = slices.DeleteFunc(pk.Installed, func(p string) bool { return p == indicatorPackage })
	return pk.save(e)
}

type packageMemory struct {
	Installed []string `json:"installed"` // von zeitly installierte Pakete
}

func loadPackages(e Env) (packageMemory, error) {
	var m packageMemory
	b, err := os.ReadFile(e.Path(packagesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

func (m packageMemory) save(e Env) error {
	if len(m.Installed) == 0 {
		return removeIfExists(e.Path(packagesFile))
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.MkdirAll(filepath.Dir(e.Path(packagesFile)), 0o700); err != nil {
		return err
	}
	return writeAtomic(e.Path(packagesFile), b, 0o600)
}
